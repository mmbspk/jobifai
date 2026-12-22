#!/usr/bin/env python3
"""Plan PR checks from changed files and Go's reverse import graph."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
SHARED = {'go.mod', 'go.sum', 'Makefile', 'Dockerfile', '.golangci.yml'}
CACHE_RECORD = Path('/tmp/jobifai-verified-go/success.json')


def is_documentation(file):
    return file.endswith('.md') and (file.startswith('docs/') or file in {'README.md', 'AGENTS.md', 'CONTRIBUTING.md', 'CHANGELOG.md'})


def go_fingerprint(entries, selected, toolchain, image):
    included = []
    for entry in entries:
        metadata, file = entry.split(chr(9), 1)
        # These files cannot change Go tests, their browser version, or runtime assets.
        if file.startswith('web/e2e/') or is_documentation(file) or (file.startswith('web/') and re.search(r'\.test\.[jt]sx?$', file)):
            continue
        included.append((file, metadata))
    payload = [sorted(included), sorted(selected), toolchain, image]
    return hashlib.sha256(json.dumps(payload, sort_keys=True).encode()).hexdigest()


def decode_packages(raw):
    decoder, packages = json.JSONDecoder(), []
    while raw.strip():
        value, end = decoder.raw_decode(raw.lstrip())
        raw = raw.lstrip()[end:]
        if '/node_modules/' not in value['Dir']:
            packages.append(value)
    return packages


def plan(files, packages, root=ROOT, force_full=False):
    by_name = {p['ImportPath']: p for p in packages}
    by_dir = {Path(p['Dir']).relative_to(root).as_posix(): p['ImportPath'] for p in packages}
    edges = {name: set(p.get('Imports', []) + p.get('Deps', []) + p.get('TestImports', []) + p.get('XTestImports', [])) for name, p in by_name.items()}
    full = force_full
    go_seeds, production_seeds, specs = set(), set(), set()
    frontend = e2e = scripts = False
    for file in files:
        path = PurePosixPath(file)
        if file in SHARED or file.startswith('.github/') or file.startswith('scripts/'):
            full = True
        elif file.startswith('web/e2e/') and file.endswith('.spec.ts'):
            e2e = True
            if (root / file).is_file():
                specs.add(file.removeprefix('web/'))
            else:
                # A removed spec still needs the remaining browser suite.
                e2e, specs = True, set()
                full = True
        elif file.startswith('web/e2e/') or file == 'web/playwright.config.ts':
            e2e, specs = True, set()
        elif file == 'web/linkedin-resolver-check.cjs':
            scripts = True
        elif file.startswith('web/'):
            frontend = True
            if not re.search(r'\.test\.[jt]sx?$', file):
                e2e, specs = True, set()
        elif file.startswith(('internal/', 'cmd/')):
            owner = next((by_dir[parent.as_posix()] for parent in path.parents if parent.as_posix() in by_dir), None)
            if owner is None:
                full = True
            else:
                go_seeds.add(owner)
                if not file.endswith('_test.go'):
                    production_seeds.add(owner)
                    e2e = True
        elif is_documentation(file):
            pass
        else:
            # Unknown assets/configuration may be used at runtime or in tests.
            full = True
    impacted = set(production_seeds)
    while True:
        expanded = impacted | {name for name, imports in edges.items() if imports & impacted}
        if expanded == impacted:
            break
        impacted = expanded
    selected = set(by_name) if full else go_seeds | impacted
    reachable = set(selected)
    pending = list(selected)
    while pending:
        for imported in edges.get(pending.pop(), set()):
            if imported not in reachable:
                reachable.add(imported)
                pending.append(imported)
    browser = any(p == 'github.com/go-rod/rod' or p.startswith('github.com/go-rod/rod/') for p in reachable)
    scripts = scripts or full or any(p.endswith(('/internal/bot', '/internal/jobpage')) for p in selected)
    # Source/configuration changes override any narrower spec selection, regardless of order.
    only_specs = bool(files) and all(f.startswith('web/e2e/') and f.endswith('.spec.ts') and (root / f).is_file() for f in files)
    return {'full': full, 'go_packages': sorted(selected), 'browser': browser,
            'frontend': frontend or full, 'scripts': scripts, 'e2e': e2e or full,
            'e2e_specs': sorted(specs) if only_specs and not full else []}


def check(cmd, **kwargs):
    subprocess.run(cmd, check=True, **kwargs)


def local_go_patterns(packages, module):
    if any(p != module and not p.startswith(module + '/') for p in packages):
        raise ValueError('Selected package is outside the local module')
    return ['.' if p == module else './' + p[len(module) + 1:] for p in packages]


def merge_atomic_coverage(profiles, destination):
    blocks = {}
    for profile in profiles:
        lines = Path(profile).read_text().splitlines()
        if not lines or lines[0] != 'mode: atomic':
            raise ValueError('Expected race-enabled atomic coverage')
        for line in lines[1:]:
            block, statements, count = line.rsplit(' ', 2)
            if block in blocks and blocks[block][0] != int(statements):
                raise ValueError('Coverage blocks disagree')
            previous = blocks.get(block, (int(statements), 0))
            blocks[block] = (previous[0], previous[1] + int(count))
    Path(destination).write_text('mode: atomic\n' + ''.join(
        f'{block} {statements} {count}\n' for block, (statements, count) in sorted(blocks.items())))


def bot_shard_count():
    value = os.environ.get('JOBIFAI_BOT_SHARDS', '4')
    if not value.isdigit() or int(value) < 1:
        raise ValueError('JOBIFAI_BOT_SHARDS must be a positive integer')
    return int(value)


def run_go_tests(packages):
    timeout = os.environ.get('GO_TEST_TIMEOUT', '45m')
    if not re.fullmatch(r'\d+[hms]', timeout):
        raise ValueError('GO_TEST_TIMEOUT must look like 45m')
    base = ['go', 'test', '-race', '-count=1', '-timeout=' + timeout]
    bot = next((package for package in packages if package.endswith('/internal/bot')), None)
    if bot is None:
        check(base + ['-coverprofile=coverage.out'] + packages, cwd=ROOT)
        return
    # This package's Chromium fixtures exceed one 45-minute invocation. Run
    # every top-level test/seed/example exactly once across bounded processes,
    # retaining race checks and aggregating atomic coverage.
    listing = subprocess.check_output(['go', 'test', '-race', '-list', '.', bot], cwd=ROOT).decode()
    names = sorted(set(line for line in listing.splitlines() if re.fullmatch(r'(?:Test|Example|Fuzz)\w*', line)))
    if not names:
        raise ValueError('No bot tests discovered; refusing an empty qualification')
    shards = bot_shard_count()
    with tempfile.TemporaryDirectory(prefix='jobifai-go-coverage-') as temporary:
        profiles, commands = [], []
        others = [package for package in packages if package != bot]
        if others:
            profile = Path(temporary) / 'packages.out'
            check(base + ['-coverprofile=' + str(profile)] + others, cwd=ROOT)
            profiles.append(profile)
        for index in range(min(shards, len(names))):
            profile = Path(temporary) / f'bot-{index}.out'
            pattern = '^(?:' + '|'.join(re.escape(name) for name in names[index::shards]) + ')$'
            commands.append(base + ['-coverprofile=' + str(profile), '-run', pattern, bot])
            profiles.append(profile)
        with ThreadPoolExecutor(max_workers=len(commands)) as executor:
            futures = [executor.submit(check, command, cwd=ROOT) for command in commands]
            for future in futures:
                future.result()
        # A failed invocation never publishes or caches a successful profile.
        merge_atomic_coverage(profiles, ROOT / 'coverage.out')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('command', choices=['plan', 'go', 'go-lint', 'e2e', 'gate', 'record-go', 'verify-go'])
    parser.add_argument('--base')
    parser.add_argument('--full', action='store_true')
    args = parser.parse_args()
    if args.command == 'plan':
        files = [] if args.full else subprocess.check_output(['git', 'diff', '--no-renames', '--name-only', '-z', args.base + '...HEAD'], cwd=ROOT).decode().split(chr(0))[:-1]
        # Frontend-only PRs do not need to load or download the Go module graph.
        need_go = args.full or any(f in SHARED or f.startswith(('.github/', 'scripts/', 'internal/', 'cmd/')) or not (f.startswith('web/') or is_documentation(f)) for f in files)
        packages = decode_packages(subprocess.check_output(['go', 'list', '-json', './...'], cwd=ROOT).decode()) if need_go else []
        result = plan(files, packages, force_full=args.full)
        # A deleted spec's conservative full fallback requires the Go graph too.
        if result['full'] and not need_go:
            packages = decode_packages(subprocess.check_output(['go', 'list', '-json', './...'], cwd=ROOT).decode())
            result = plan(files, packages, force_full=args.full)
        result['go_fingerprint'] = ''
        if result['go_packages']:
            entries = subprocess.check_output(['git', 'ls-files', '-s', '-z'], cwd=ROOT).decode().split(chr(0))[:-1]
            toolchain = subprocess.check_output(['go', 'version'], cwd=ROOT).decode().strip()
            result['go_fingerprint'] = go_fingerprint(entries, result['go_packages'], toolchain, os.environ.get('ImageVersion', 'local'))
        print(json.dumps(result, indent=2))
        if os.environ.get('GITHUB_OUTPUT'):
            with open(os.environ['GITHUB_OUTPUT'], 'a') as output:
                for key, value in result.items():
                    output.write(key + '=' + (value if isinstance(value, str) else json.dumps(value)) + chr(10))
        if os.environ.get('GITHUB_STEP_SUMMARY'):
            with open(os.environ['GITHUB_STEP_SUMMARY'], 'a') as summary:
                summary.write('### Selected CI checks' + chr(10) + '```json' + chr(10) + json.dumps(result, indent=2) + chr(10) + '```' + chr(10))
    elif args.command in ('go', 'go-lint'):
        if 'CI_GO_PACKAGES' in os.environ:
            packages = json.loads(os.environ['CI_GO_PACKAGES'])
        else:
            # Local runs (make test) qualify every package the same way CI does.
            packages = [p['ImportPath'] for p in decode_packages(subprocess.check_output(['go', 'list', '-json', './...'], cwd=ROOT).decode())]
        if not packages:
            raise ValueError('Selected Go job has no packages')
        if args.command == 'go':
            run_go_tests(packages)
        else:
            module = subprocess.check_output(['go', 'list', '-m'], cwd=ROOT).decode().strip()
            packages = local_go_patterns(packages, module)
            check(['golangci-lint', 'run', '--timeout=10m'] + packages, cwd=ROOT)
    elif args.command == 'e2e':
        specs = json.loads(os.environ['CI_E2E_SPECS'])
        check(['npm', 'run', 'build'], cwd=ROOT / 'web')
        check(['npx', 'playwright', 'test'] + [re.escape(s) + '$' for s in specs], cwd=ROOT / 'web')
    elif args.command in ('record-go', 'verify-go'):
        fingerprint = os.environ['CI_GO_FINGERPRINT']
        packages = json.loads(os.environ['CI_GO_PACKAGES'])
        if args.command == 'record-go':
            CACHE_RECORD.parent.mkdir(parents=True, exist_ok=True)
            commit = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT).decode().strip()
            CACHE_RECORD.write_text(json.dumps({'fingerprint': fingerprint, 'packages': packages, 'commit': commit, 'image': os.environ.get('ImageVersion', 'unknown')}))
            shutil.copyfile(ROOT / 'coverage.out', CACHE_RECORD.parent / 'coverage.out')
        else:
            saved = json.loads(CACHE_RECORD.read_text())
            if saved['fingerprint'] != fingerprint or saved['packages'] != packages or saved['image'] != os.environ.get('ImageVersion', 'unknown'):
                raise ValueError('Cached Go verification does not match these inputs')
            shutil.copyfile(CACHE_RECORD.parent / 'coverage.out', ROOT / 'coverage.out')
            print('Reused successful Go lint/race/coverage checks from ' + saved['commit'])
    else:
        needs = json.loads(os.environ['CI_NEEDS'])
        if needs['changes']['result'] != 'success':
            raise ValueError('CI planning failed')
        outputs = needs['changes']['outputs']
        required = {'go-tests': bool(json.loads(outputs['go_packages'])), 'frontend': json.loads(outputs['frontend']), 'scripts': json.loads(outputs['scripts']), 'e2e': json.loads(outputs['e2e'])}
        failed = [name for name, selected in required.items() if (selected and needs[name]['result'] != 'success') or needs[name]['result'] not in ('success', 'skipped')]
        if failed:
            raise ValueError('Selected checks did not succeed: ' + ', '.join(failed))
        print('All selected CI checks passed')


if __name__ == '__main__':
    main()
