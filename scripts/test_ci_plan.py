import contextlib
import io
import json
import os
import re
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import ci_plan


class CIPlanTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.prefix = 'example.test/app/'
        def pkg(name, imports=(), test_imports=()):
            return {'ImportPath': self.prefix + name, 'Dir': str(self.root / name),
                    'Imports': list(imports), 'TestImports': list(test_imports)}
        self.packages = [pkg('internal/lib'), pkg('internal/mid', [self.prefix + 'internal/lib']),
                         pkg('internal/handler', [self.prefix + 'internal/mid']),
                         pkg('internal/testuser', test_imports=[self.prefix + 'internal/lib']),
                         pkg('internal/bot', ['github.com/go-rod/rod']), pkg('internal/db')]

    def plan(self, files, **kwargs):
        return ci_plan.plan(files, self.packages, self.root, **kwargs)

    def spec(self, name='role-generation.spec.ts'):
        file = 'web/e2e/' + name
        path = self.root / file
        path.parent.mkdir(parents=True, exist_ok=True)
        path.touch()
        return file

    def test_frontend_source_skips_go_and_runs_web_and_browser(self):
        result = self.plan(['web/src/pages/Generate.tsx'])
        self.assertEqual([], result['go_packages'])
        self.assertTrue(result['frontend'])
        self.assertTrue(result['e2e'])
        self.assertFalse(result['scripts'])

    def test_frontend_test_only_does_not_run_browser_or_go(self):
        result = self.plan(['web/src/api/resumeRole.test.ts'])
        self.assertTrue(result['frontend'])
        self.assertFalse(result['e2e'])
        self.assertEqual([], result['go_packages'])

    def test_spec_only_uses_selected_specs_without_go_or_frontend(self):
        result = self.plan([self.spec()])
        self.assertEqual(['e2e/role-generation.spec.ts'], result['e2e_specs'])
        self.assertTrue(result['e2e'])
        self.assertFalse(result['frontend'])
        self.assertEqual([], result['go_packages'])

    def test_shared_browser_helper_and_mixed_source_use_all_specs_in_either_order(self):
        spec = self.spec()
        for files in ([spec, 'web/src/api/resume.ts'], ['web/src/api/resume.ts', spec],
                      [spec, 'web/e2e/helpers/auth.ts']):
            self.assertEqual([], self.plan(files)['e2e_specs'])

    def test_deleted_spec_falls_back_to_full(self):
        result = self.plan(['web/e2e/deleted.spec.ts'])
        self.assertTrue(result['full'])
        self.assertEqual(6, len(result['go_packages']))

    def test_production_go_change_includes_transitive_and_test_dependents(self):
        result = self.plan(['internal/lib/value.go'])
        self.assertEqual([self.prefix + x for x in ['internal/handler', 'internal/lib', 'internal/mid', 'internal/testuser']], result['go_packages'])
        self.assertTrue(result['e2e'])
        self.assertFalse(result['frontend'])

    def test_go_test_only_selects_own_package(self):
        result = self.plan(['internal/lib/value_test.go'])
        self.assertEqual([self.prefix + 'internal/lib'], result['go_packages'])
        self.assertFalse(result['e2e'])

    def test_embedded_assets_select_owner_and_dependents(self):
        result = self.plan(['internal/db/migrations/068_role_document_generation.sql'])
        self.assertEqual([self.prefix + 'internal/db'], result['go_packages'])
        self.assertTrue(result['e2e'])

    def test_browser_dependency_in_test_imports_installs_chromium(self):
        self.packages[0]['TestImports'] = [self.prefix + 'internal/bot']
        self.assertTrue(self.plan(['internal/lib/value_test.go'])['browser'])

    def test_browser_runtime_dependency_through_external_wrapper(self):
        self.packages[0]['Deps'] = ['github.com/go-rod/rod']
        self.assertTrue(self.plan(['internal/lib/value_test.go'])['browser'])

    def test_main_and_shared_or_unknown_changes_run_all_checks(self):
        for files, kwargs in [([], {'force_full': True}), (['go.mod'], {}),
                              (['.github/workflows/ci.yml'], {}), (['resume_markets/a.yaml'], {}),
                              (['internal/removed/value.go'], {}), (['docs/fixture.json'], {}),
                              (['prompts/resume.md'], {})]:
            result = self.plan(files, **kwargs)
            for key in ['full', 'frontend', 'e2e', 'browser', 'scripts']:
                self.assertTrue(result[key])
            self.assertEqual(6, len(result['go_packages']))

    def test_docs_only_selects_no_expensive_jobs(self):
        result = self.plan(['README.md', 'docs/api.md'])
        self.assertEqual([], result['go_packages'])
        for key in ['full', 'frontend', 'e2e', 'browser', 'scripts']:
            self.assertFalse(result[key])

    def test_multiple_json_objects_and_node_module_filter(self):
        raw = '  ' + json.dumps(self.packages[0]) + '\n' + json.dumps({'ImportPath': 'vendor', 'Dir': str(self.root / 'web/node_modules/vendor')})
        self.assertEqual([self.packages[0]], ci_plan.decode_packages(raw))

    def test_go_result_identity_tracks_code_tests_dependencies_and_runner(self):
        entries = ['100644 original 0' + chr(9) + 'internal/lib/value.go',
                   '100644 tests 0' + chr(9) + 'internal/lib/value_test.go',
                   '100644 lock 0' + chr(9) + 'web/package-lock.json',
                   '100644 ui 0' + chr(9) + 'web/src/pages/Generate.tsx']
        def fingerprint(values=entries, selected=['internal/lib'], compiler='go1.25', image='ubuntu-image-1'):
            return ci_plan.go_fingerprint(values, selected, compiler, image)
        base = fingerprint()
        for index in range(len(entries)):
            modified = entries.copy()
            modified[index] = modified[index].replace('100644 ', '100644 changed-')
            self.assertNotEqual(base, fingerprint(modified))
        for optional in ['web/e2e/role-generation.spec.ts', 'web/src/api/resumeRole.test.ts', 'docs/api.md']:
            self.assertEqual(base, fingerprint(entries + ['100644 updated 0' + chr(9) + optional]))
        self.assertNotEqual(base, fingerprint(selected=['internal/lib', 'internal/handler']))
        self.assertNotEqual(base, fingerprint(compiler='go1.26'))
        self.assertNotEqual(base, fingerprint(image='ubuntu-image-2'))
        self.assertNotEqual(base, fingerprint(entries + ['100644 updated 0' + chr(9) + 'docs/fixture.json']))
        self.assertNotEqual(base, fingerprint(entries + ['100644 updated 0' + chr(9) + 'prompts/resume.md']))

    def test_cached_go_provenance_and_coverage_must_match_current_plan(self):
        (self.root / 'coverage.out').write_text('mode: atomic')
        record = self.root / 'cache/success.json'
        env = {'CI_GO_FINGERPRINT': 'exact-fingerprint', 'CI_GO_PACKAGES': '["internal/lib"]'}
        with patch.object(ci_plan, 'ROOT', self.root), patch.object(ci_plan, 'CACHE_RECORD', record), patch.dict(os.environ, env), patch.object(ci_plan.subprocess, 'check_output', return_value=b'verified-commit'), contextlib.redirect_stdout(io.StringIO()):
            with patch('sys.argv', ['ci_plan.py', 'record-go']):
                ci_plan.main()
            (self.root / 'coverage.out').unlink()
            with patch('sys.argv', ['ci_plan.py', 'verify-go']):
                ci_plan.main()
                self.assertEqual('mode: atomic', (self.root / 'coverage.out').read_text())
                with patch.dict(os.environ, {'CI_GO_FINGERPRINT': 'different-inputs'}), self.assertRaises(ValueError):
                    ci_plan.main()
                with patch.dict(os.environ, {'CI_GO_PACKAGES': '["internal/other"]'}), self.assertRaises(ValueError):
                    ci_plan.main()
                with patch.dict(os.environ, {'ImageVersion': 'different-runner'}), self.assertRaises(ValueError):
                    ci_plan.main()

    def test_gate_rejects_missing_selected_checks_and_failed_planner(self):
        outputs = {'go_packages': '[]', 'frontend': 'false', 'scripts': 'false', 'e2e': 'true'}
        needs = {'changes': {'result': 'success', 'outputs': outputs},
                 **{name: {'result': 'skipped'} for name in ['go-tests', 'frontend', 'scripts', 'e2e']}}
        def gate():
            with patch('sys.argv', ['ci_plan.py', 'gate']), patch.dict(os.environ, {'CI_NEEDS': json.dumps(needs)}), contextlib.redirect_stdout(io.StringIO()):
                ci_plan.main()
        with self.assertRaises(ValueError):
            gate()
        needs['e2e']['result'] = 'success'
        gate()
        needs['frontend']['result'] = 'failure'
        with self.assertRaises(ValueError):
            gate()
        needs['frontend']['result'] = 'skipped'
        needs['changes']['result'] = 'failure'
        with self.assertRaises(ValueError):
            gate()

    def test_browser_runner_passes_escaped_file_patterns_as_arguments(self):
        with patch('sys.argv', ['ci_plan.py', 'e2e']), patch.dict(os.environ, {'CI_E2E_SPECS': '["e2e/role [draft].spec.ts"]'}), patch.object(ci_plan, 'check') as run:
            ci_plan.main()
        self.assertEqual(['npx', 'playwright', 'test', r'e2e/role\ \[draft\]\.spec\.ts$'], run.call_args_list[1].args[0])


    def test_linter_uses_local_paths_while_retaining_import_identity(self):
        module = 'example.test/app'
        self.assertEqual(['.', './internal/handler'], ci_plan.local_go_patterns([module, module + '/internal/handler'], module))
        with self.assertRaises(ValueError):
            ci_plan.local_go_patterns(['example.test/app-other/internal/handler'], module)

    def test_go_lint_subcommand_passes_relative_paths_to_the_linter(self):
        module = 'example.test/app'
        packages = [module, module + '/internal/bot', module + '/internal/handler']
        with patch('sys.argv', ['ci_plan.py', 'go-lint']), patch.dict(os.environ, {'CI_GO_PACKAGES': json.dumps(packages)}), patch.object(ci_plan.subprocess, 'check_output', return_value=module.encode()), patch.object(ci_plan, 'check') as run:
            ci_plan.main()
        run.assert_called_once_with(['golangci-lint', 'run', '--timeout=10m', '.', './internal/bot', './internal/handler'], cwd=ci_plan.ROOT)

    def test_bot_batches_partition_every_test_seed_and_example_and_keep_race_coverage(self):
        packages = ['example.test/app/internal/bot', 'example.test/app/internal/handler']
        commands = []
        def run(command, **kwargs):
            commands.append(command)
            profile = next(arg.split('=', 1)[1] for arg in command if arg.startswith('-coverprofile='))
            Path(profile).write_text('mode: atomic\napp/bot.go:1.1,2.2 1 1\n')
        listing = b'TestZulu\nTestAlpha\nExampleBot\nExample\nFuzzAnswer\nBenchmarkBot\nok package\n'
        with patch.object(ci_plan, 'ROOT', self.root), patch.object(ci_plan.subprocess, 'check_output', return_value=listing), patch.object(ci_plan, 'check', side_effect=run):
            ci_plan.run_go_tests(packages)
        batches = [command for command in commands if '-run' in command]
        self.assertEqual(4, len(batches))
        names = ['TestZulu', 'TestAlpha', 'ExampleBot', 'Example', 'FuzzAnswer']
        for name in names:
            self.assertEqual(1, sum(bool(re.fullmatch(command[command.index('-run') + 1], name)) for command in batches))
        for command in commands:
            self.assertIn('-race', command)
            self.assertIn('-count=1', command)
            self.assertIn('-timeout=45m', command)
        self.assertEqual('mode: atomic\napp/bot.go:1.1,2.2 1 5\n', (self.root / 'coverage.out').read_text())

    def test_bot_shard_count_and_timeout_are_configurable_and_validated(self):
        listing = b'TestA\nTestB\nTestC\nTestD\nTestE\n'
        commands = []
        def run(command, **kwargs):
            commands.append(command)
            profile = next(arg.split('=', 1)[1] for arg in command if arg.startswith('-coverprofile='))
            Path(profile).write_text('mode: atomic\napp/bot.go:1.1,2.2 1 1\n')
        env = {'JOBIFAI_BOT_SHARDS': '3', 'GO_TEST_TIMEOUT': '30m'}
        with patch.dict(os.environ, env), patch.object(ci_plan, 'ROOT', self.root), patch.object(ci_plan.subprocess, 'check_output', return_value=listing), patch.object(ci_plan, 'check', side_effect=run):
            ci_plan.run_go_tests(['example.test/app/internal/bot'])
        self.assertEqual(3, len(commands))
        for name in ['TestA', 'TestB', 'TestC', 'TestD', 'TestE']:
            self.assertEqual(1, sum(bool(re.fullmatch(command[command.index('-run') + 1], name)) for command in commands))
        for command in commands:
            self.assertIn('-timeout=30m', command)
        for bad in [{'JOBIFAI_BOT_SHARDS': '0'}, {'JOBIFAI_BOT_SHARDS': 'two'}, {'GO_TEST_TIMEOUT': '45'}, {'GO_TEST_TIMEOUT': '45m -run x'}]:
            with patch.dict(os.environ, bad), patch.object(ci_plan.subprocess, 'check_output', return_value=listing), patch.object(ci_plan, 'check'), self.assertRaises(ValueError):
                ci_plan.run_go_tests(['example.test/app/internal/bot'])

    def test_local_go_run_without_a_plan_selects_every_module_package(self):
        listing = json.dumps({'ImportPath': 'example.test/app', 'Dir': str(self.root)}) + json.dumps({'ImportPath': 'example.test/app/web/node_modules/x', 'Dir': str(self.root / 'web/node_modules/x')})
        environment = {k: v for k, v in os.environ.items() if k != 'CI_GO_PACKAGES'}
        with patch('sys.argv', ['ci_plan.py', 'go']), patch.dict(os.environ, environment, clear=True), patch.object(ci_plan.subprocess, 'check_output', return_value=listing.encode()), patch.object(ci_plan, 'run_go_tests') as run:
            ci_plan.main()
        run.assert_called_once_with(['example.test/app'])

    def test_bot_batch_failure_cannot_publish_successful_coverage(self):
        with patch.object(ci_plan, 'ROOT', self.root), patch.object(ci_plan.subprocess, 'check_output', return_value=b'TestAlpha\nTestBeta\n'), patch.object(ci_plan, 'check', side_effect=RuntimeError('fixture failed')):
            with self.assertRaises(RuntimeError):
                ci_plan.run_go_tests(['example.test/app/internal/bot'])
        self.assertFalse((self.root / 'coverage.out').exists())

    def test_empty_bot_listing_is_a_failure(self):
        with patch.object(ci_plan.subprocess, 'check_output', return_value=b'ok package\n'):
            with self.assertRaises(ValueError):
                ci_plan.run_go_tests(['example.test/app/internal/bot'])

    def test_other_packages_keep_the_complete_existing_invocation(self):
        packages = ['example.test/app/internal/handler']
        with patch.object(ci_plan, 'check') as run:
            ci_plan.run_go_tests(packages)
        run.assert_called_once_with(['go', 'test', '-race', '-count=1', '-timeout=45m', '-coverprofile=coverage.out'] + packages, cwd=ci_plan.ROOT)

    def test_coverage_merge_rejects_different_sources_and_modes(self):
        first, second = self.root / 'first.out', self.root / 'second.out'
        first.write_text('mode: atomic\napp/bot.go:1.1,2.2 1 1\n')
        for contents in ['mode: set\n', 'mode: atomic\napp/bot.go:1.1,2.2 2 1\n']:
            second.write_text(contents)
            with self.assertRaises(ValueError):
                ci_plan.merge_atomic_coverage([first, second], self.root / 'coverage.out')


if __name__ == '__main__':
    unittest.main()
