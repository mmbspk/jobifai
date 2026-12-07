// Local UX prototype. No accounts, applications, or backend data are modified.
(() => {
  const el = id => document.getElementById(id);
  const sampleMatches = [
    { id: 1, code: 'A', color: 'var(--brand-indigo)', title: 'Operations Manager', company: 'Example employer A', type: 'Permanent', loc: 'Melbourne, AU', score: '8.8 / 10' },
    { id: 2, code: 'B', color: 'var(--brand-indigo)', title: 'Project Coordinator', company: 'Example employer B', type: 'Contract', loc: 'Sydney, AU', score: '8.4 / 10' },
    { id: 3, code: 'C', color: 'var(--brand-indigo)', title: 'Community Services Coordinator', company: 'Example employer C', type: 'Permanent', loc: 'Brisbane, AU', score: '7.9 / 10' },
  ];
  let state;
  let lastFocus;
  let toastTimer;
  const drawerBody = document.querySelector('.drawer-body');
  const drawerActions = document.querySelector('.drawer-actions');
  const arrow = '<svg class="arrow-muted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75"><polyline points="9 18 15 12 9 6"/></svg>';
  const esc = value => String(value).replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const kv = (label, value) => '<div class="drawer-kv"><span>'+esc(label)+'</span><span>'+esc(value)+'</span></div>';
  const note = text => '<div class="drawer-note">'+esc(text)+'</div>';

  function reset(mode) {
    state = {
      mode, board: 'LinkedIn', status: mode === 'setup' ? 'ready' : 'running',
      steps: mode === 'setup' ? [true, false, false] : [true, true, true],
      setupOpen: mode === 'setup', review: true, halal: false, limit: 40,
      applied: mode === 'setup' ? 0 : 12, skipped: mode === 'setup' ? 0 : 4,
      pending: mode === 'setup' ? [] : [1, 2], queued: [], dismissed: [],
      matches: mode === 'setup' ? [] : [...sampleMatches],
      logQuery: '', autoScroll: true,
      logs: mode === 'setup' ? [] : [
        {time:'10:42:01', level:'info', message:'Connected to LinkedIn · demo session'},
        {time:'10:42:02', level:'info', message:'Searching Operations Manager and Project Coordinator'},
        {time:'10:42:04', level:'ai', message:'Operations Manager · fit score 8.8/10'},
        {time:'10:42:06', level:'success', message:'Tailored resume and cover letter prepared'},
        {time:'10:42:07', level:'warning', message:'Waiting for your review before submission'},
        {time:'10:42:09', level:'ai', message:'Project Coordinator · fit score 8.4/10 · documents ready'},
      ],
    };
    el('logSearch').value = '';
    render();
  }

  function toast(message) {
    el('toast').textContent = message;
    el('toast').classList.add('show');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el('toast').classList.remove('show'), 3500);
  }

  function log(message, level = 'info') {
    state.logs.push({time:new Date().toLocaleTimeString([], {hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false}), level, message});
    renderLogs();
  }

  function renderLogs() {
    const query = state.logQuery.trim().toLowerCase();
    const visible = state.logs.filter(entry => !query || entry.message.toLowerCase().includes(query));
    const labels = {info:'INFO', ai:'AI', success:'OK', warning:'WARN'};
    el('termLogs').replaceChildren(...visible.map(entry => {
      const line = document.createElement('div');
      line.className = 'term-line';
      line.dataset.level = entry.level;
      const time = document.createElement('time');
      time.className = 'log-time'; time.textContent = entry.time;
      const level = document.createElement('span');
      level.className = 'log-level'; level.textContent = labels[entry.level];
      const message = document.createElement('span');
      message.className = 'log-message';
      if (query) {
        let offset = 0;
        const text = entry.message;
        const lower = text.toLowerCase();
        let index = lower.indexOf(query);
        while (index !== -1) {
          message.append(document.createTextNode(text.slice(offset,index)));
          const mark = document.createElement('mark');
          mark.textContent = text.slice(index,index+query.length); message.append(mark);
          offset = index + query.length; index = lower.indexOf(query,offset);
        }
        message.append(document.createTextNode(text.slice(offset)));
      } else message.textContent = entry.message;
      line.append(time,level,message);
      return line;
    }));
    if (!visible.length) {
      const empty = document.createElement('p'); empty.className = 'logs-empty';
      empty.textContent = query ? 'No matching log lines.' : 'Your search logs will appear here.';
      el('termLogs').append(empty);
    }
    if (state.autoScroll && !query) el('termLogs').scrollTop = el('termLogs').scrollHeight;
    el('autoScrollLogsBtn').setAttribute('aria-pressed',String(state.autoScroll));
    el('logCount').textContent = (query ? visible.length + ' of ' : '') + state.logs.length + (state.logs.length === 1 ? ' line' : ' lines');
    const labelsByState = {running:'Live demo', paused:'Paused demo', stopped:'Last demo run', ready:'Demo idle'};
    el('logConnection').textContent = labelsByState[state.status];
    el('logConnection').dataset.status = state.status;
    const current = state.matches.find(match=>state.pending.includes(match.id));
    el('logCurrentJob').textContent = current ? current.title + ' · ' + current.company : state.status === 'running' ? 'Searching your target roles' : 'No role in progress';
  }

  function render() {
    const ready = state.steps.every(Boolean);
    const count = state.pending.length;
    const reviewing = state.review && count > 0;
    for (const [id, active] of [['btnPopulated', state.mode === 'populated'], ['btnSetup', state.mode === 'setup'], ['boardLinkedIn', state.board === 'LinkedIn'], ['boardSeek', state.board === 'SEEK']]) {
      el(id).classList.toggle('active', active);
      el(id).setAttribute('aria-pressed', String(active));
    }
    el('greetingSub').textContent = !ready ? 'Complete setup to start your search.' : reviewing
      ? count + ' application' + (count === 1 ? '' : 's') + ' need' + (count === 1 ? 's' : '') + ' your review before submission.'
      : state.queued.length ? state.queued.length + ' approved for the demo queue. No real applications are sent.' : 'Your search and application controls are ready.';
    el('setupSummaryText').textContent = !ready
      ? 'Setup guide — ' + state.steps.filter(Boolean).length + ' of 3 required steps done'
      : 'Setup complete · Review-before-submit: ' + (state.review ? 'On' : 'Off') + ' · Halal filter: ' + (state.halal ? 'On' : 'Off');
    el('setupSteps').style.display = state.setupOpen ? 'flex' : 'none';
    el('setupToggle').setAttribute('aria-expanded', String(state.setupOpen));
    el('setupToggle').setAttribute('aria-controls', 'setupSteps');
    document.querySelectorAll('[data-step]').forEach(check => check.classList.toggle('done', state.steps[Number(check.dataset.step)]));
    document.querySelectorAll('[data-complete-step]').forEach(button => {
      button.textContent = state.steps[Number(button.dataset.completeStep)] ? 'Done' : 'Mark done';
      button.disabled = state.steps[Number(button.dataset.completeStep)];
    });
    const statusNames = {running: 'Running', paused: 'Paused', stopped: 'Stopped', ready: 'Ready'};
    el('autoBadge').textContent = ready ? statusNames[state.status] : 'Setup required';
    el('autoBadge').className = 'status-badge' + (state.status === 'paused' ? ' paused' : state.status === 'stopped' ? ' stopped' : '');
    el('autoTitle').textContent = ready ? 'Automation is ' + state.status : 'Complete your setup';
    el('autoSub').textContent = !ready ? 'Add your target roles and connect a job board before starting.'
      : state.status === 'running' ? 'Searching ' + state.board + ' for Operations Manager & Project Coordinator.'
      : state.status === 'paused' ? 'Your search is paused. Resume when you are ready.' : 'Choose a platform, then start your search.';
    el('autoPrimaryBtn').textContent = state.status === 'running' ? 'Pause' : state.status === 'paused' ? 'Resume' : 'Start automation';
    el('autoPrimaryBtn').disabled = !ready;
    el('autoStopBtn').style.display = ['running', 'paused'].includes(state.status) ? 'inline-flex' : 'none';
    el('limitCount').textContent = state.applied + ' / ' + state.limit;
    el('limitFill').style.width = Math.min(100, state.applied / state.limit * 100) + '%';
    el('reviewBanner').style.display = reviewing ? 'flex' : 'none';
    document.querySelector('.overview-grid').classList.toggle('no-review', !reviewing);
    el('navReview').style.display = state.review ? '' : 'none';
    el('navReviewBadge').textContent = count;
    el('navReviewBadge').style.display = reviewing ? 'inline-block' : 'none';
    document.querySelector('.review-pill').textContent = 'Needs review (' + count + ')';
    const next = sampleMatches.find(match => match.id === state.pending[0]);
    if (next) {
      document.querySelector('.review-title').textContent = next.title + ' · ' + next.company;
      document.querySelector('.review-meta').textContent = 'Score ' + next.score + ' · Tailored resume & cover letter ready';
    }
    el('valApplied').textContent = state.applied;
    el('valMatches').textContent = state.matches.length;
    el('valSkipped').textContent = state.skipped;
    el('matchesList').innerHTML = state.matches.length ? state.matches.map(match =>
      '<button class="match-row" type="button" data-match-id="'+match.id+'"><span class="emp-badge" style="background:'+match.color+'">'+match.code+'</span><span><span class="role-title" style="display:block">'+esc(match.title)+'</span><span class="role-type">'+esc(match.company)+' · '+match.type+'</span></span><span class="role-loc">'+match.loc+'</span><span class="role-score">'+match.score+'</span>'+arrow+'</button>'
    ).join('') : '<div class="empty-matches">No matches yet. Complete setup and start a search.</div>';
    el('matchesList').querySelectorAll('[data-match-id]').forEach(button => button.addEventListener('click', () => inspectMatch(sampleMatches.find(match => match.id === Number(button.dataset.matchId)))));
    renderLogs();
  }

  function closeDrawer() {
    el('drawerBackdrop').classList.remove('open');
    document.querySelector('.app-shell').inert = false;
    document.querySelector('.proto-bar').inert = false;
    document.body.style.overflow = '';
    lastFocus?.focus();
  }

  function openPanel(title, subtitle, body, actions = []) {
    if (!el('drawerBackdrop').classList.contains('open')) lastFocus = document.activeElement;
    el('drawerTitle').textContent = title;
    el('drawerSubtitle').textContent = subtitle;
    drawerBody.innerHTML = body;
    drawerActions.replaceChildren();
    for (const [label, handler, primary] of actions) {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = primary ? 'btn-primary' : 'btn-secondary';
      button.textContent = label;
      button.addEventListener('click', handler);
      drawerActions.append(button);
    }
    if (!actions.length) {
      const button = document.createElement('button');
      button.type = 'button'; button.className = 'btn-secondary'; button.textContent = 'Done';
      button.addEventListener('click', closeDrawer); drawerActions.append(button);
    }
    el('drawerBackdrop').classList.add('open');
    document.querySelector('.app-shell').inert = true;
    document.querySelector('.proto-bar').inert = true;
    document.body.style.overflow = 'hidden';
    el('drawerClose').focus();
  }

  function inspectMatch(match) {
    if (!match) return openPanel('You’re all caught up', 'Review queue', note('No applications need review right now.'));
    const pending = state.pending.includes(match.id);
    const actions = [['View documents', () => documents(match), false]];
    if (pending) actions.unshift(['Approve for queue', () => {
      state.pending = state.pending.filter(id => id !== match.id); state.queued.push(match.id);
      log('Approved ' + match.title + ' for the demo queue — not submitted', 'success');
      closeDrawer(); render(); toast('Approved for the demo queue. No application was sent.');
    }, true]);
    if (!state.dismissed.includes(match.id)) actions.push(['Skip role', () => {
      state.pending = state.pending.filter(id => id !== match.id);
      state.matches = state.matches.filter(item => item.id !== match.id);
      state.dismissed.push(match.id); state.skipped++;
      log('Skipped ' + match.title, 'warning'); closeDrawer(); render(); toast('Role skipped in this demo.');
    }, false]);
    openPanel(match.title, match.company + ' · ' + match.loc,
      kv('Match score', match.score) + kv('Employment type', match.type) + kv('Application flow', 'LinkedIn Easy Apply · example') +
      kv('Documents', 'Tailored resume + cover letter') + kv('Halal filter', state.halal ? 'Enabled · demonstration' : 'Not enabled') +
      note('Illustrative match: experience in coordinating teams, projects and operations. Review the documents before approving. This prototype never submits an application.'), actions);
  }

  function documents(match) {
    openPanel('Saved documents', match ? match.title + ' · example versions' : 'Resumes and cover letters',
      kv('Resume', 'Operations resume · v3 · Default') + kv('Cover letter', 'General cover letter · v2') +
      note('Illustrative resume excerpt: coordinated community projects, managed schedules and supported day-to-day operations. In the app, open a saved version to preview, tailor or download it.'),
      match ? [['Back to application', () => inspectMatch(match), true]] : []);
  }

  function settings() {
    openPanel('Application settings', 'Changes affect this prototype only',
      '<label><input id="reviewSetting" type="checkbox" '+(state.review?'checked':'')+'> Review before submission</label>' +
      '<label><input id="halalSetting" type="checkbox" '+(state.halal?'checked':'')+'> Optional Halal job filter</label>' +
      note('The optional Halal filter checks roles and employers against Islamic employment ethics.') +
      '<label>Daily application limit<input id="dailyLimit" type="number" min="1" max="200" value="'+state.limit+'"></label>' +
      note('Automatic submission only works for supported application flows. Turning review off does not submit previously queued applications.'),
      [['Save demo settings', () => {
        if (!el('dailyLimit').reportValidity()) return;
        state.review = el('reviewSetting').checked; state.halal = el('halalSetting').checked;
        state.limit = Number(el('dailyLimit').value); closeDrawer(); render(); toast('Demo settings saved.');
      }, true]]);
  }

  function generate() {
    openPanel('Bring your own role', 'Generate',
      '<label for="jobDescription">Job URL or description</label><textarea id="jobDescription" placeholder="Paste a job URL or description"></textarea>' +
      note('This demo opens an illustrative result. It does not fetch the URL or use AI credits.'),
      [['Preview example result', () => {
        if (!el('jobDescription').value.trim()) { el('jobDescription').focus(); return; }
        inspectMatch(sampleMatches[1]);
      }, true]]);
  }

  el('btnPopulated').addEventListener('click', () => reset('populated'));
  el('btnSetup').addEventListener('click', () => reset('setup'));
  el('setupToggle').addEventListener('click', () => {state.setupOpen = !state.setupOpen; render();});
  document.querySelectorAll('[data-complete-step]').forEach(button => button.addEventListener('click', () => {
    state.steps[Number(button.dataset.completeStep)] = true; render();
    toast(state.steps.every(Boolean) ? 'Demo setup complete. You can start a sample search.' : 'Demo setup step completed.');
  }));
  for (const [id, board] of [['boardLinkedIn', 'LinkedIn'], ['boardSeek', 'SEEK']]) {
    el(id).addEventListener('click', () => {
      if (['running','paused'].includes(state.status)) return toast('Stop the current search before switching platforms.');
      state.board = board; render();
    });
  }
  el('autoPrimaryBtn').addEventListener('click', () => {
    if (!state.steps.every(Boolean)) return;
    state.status = state.status === 'running' ? 'paused' : 'running';
    if (state.mode === 'setup' && state.status === 'running') {
      state.mode = 'populated'; state.matches = [...sampleMatches]; state.pending = state.review ? [1,2] : []; state.setupOpen = false;
    }
    log('Demo automation ' + state.status + ' on ' + state.board); render();
  });
  el('autoStopBtn').addEventListener('click', () => {state.status = 'stopped'; log('Demo automation stopped'); render();});
  el('changeLimitBtn').addEventListener('click', settings);
  el('settingsBtn').addEventListener('click', settings);
  el('openReviewBtn').addEventListener('click', () => inspectMatch(sampleMatches.find(match => match.id === state.pending[0])));
  el('drawerClose').addEventListener('click', closeDrawer);
  el('drawerBackdrop').addEventListener('click', event => {if (event.target === el('drawerBackdrop')) closeDrawer();});
  document.addEventListener('keydown', event => {
    if (event.key === 'Escape') {closeDrawer(); el('sidebar').classList.remove('open'); el('menuBtn').setAttribute('aria-expanded','false');}
    if (event.key !== 'Tab' || !el('drawerBackdrop').classList.contains('open')) return;
    const controls = [...el('drawerBackdrop').querySelectorAll('button, input, textarea, select, a[href]')].filter(control => !control.disabled);
    if (event.shiftKey && document.activeElement === controls[0]) {event.preventDefault(); controls.at(-1).focus();}
    if (!event.shiftKey && document.activeElement === controls.at(-1)) {event.preventDefault(); controls[0].focus();}
  });
  el('clearLogsBtn').addEventListener('click', () => {state.logs = []; renderLogs();});
  el('logSearch').addEventListener('input', () => {state.logQuery = el('logSearch').value; renderLogs();});
  el('autoScrollLogsBtn').addEventListener('click', () => {state.autoScroll = !state.autoScroll; renderLogs();});
  el('termLogs').addEventListener('scroll', () => {
    if (state.logQuery) return;
    const panel = el('termLogs');
    state.autoScroll = panel.scrollHeight - panel.scrollTop - panel.clientHeight < 24;
    el('autoScrollLogsBtn').setAttribute('aria-pressed', String(state.autoScroll));
  });
  el('logsPanel').addEventListener('keydown', event => {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'f') {event.preventDefault(); el('logSearch').focus();}
    if (event.key === 'Escape' && event.target === el('logSearch')) {state.logQuery = ''; el('logSearch').value = ''; renderLogs();}
  });
  el('menuBtn').setAttribute('aria-controls','sidebar');
  el('menuBtn').setAttribute('aria-expanded','false');
  el('menuBtn').addEventListener('click', () => {el('sidebar').classList.toggle('open'); el('menuBtn').setAttribute('aria-expanded',String(el('sidebar').classList.contains('open')));});
  document.querySelectorAll('[data-nav]').forEach(button => button.addEventListener('click', () => {
    el('sidebar').classList.remove('open'); el('menuBtn').setAttribute('aria-expanded','false');
    const name = button.dataset.nav;
    if (name === 'Home') window.scrollTo({top:0,behavior:'smooth'});
    else if (name === 'Review') inspectMatch(sampleMatches.find(match => match.id === state.pending[0]));
    else if (name === 'Top Matches') document.querySelector('.matches-section').scrollIntoView({behavior:'smooth'});
    else if (name === 'Logs') {el('logsPanel').scrollIntoView({behavior:window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth',block:'nearest'}); el('logsPanel').focus({preventScroll:true});}
    else if (name === 'Documents') documents();
    else if (name === 'Generate') generate();
    else if (name === 'Settings') settings();
    else openPanel(name, 'Illustrative application history',
      name === 'Applied' ? kv('Submitted today', state.applied) + kv('Approved in this demo', state.queued.length) + note('Approval adds a role to the queue; it does not count as a submitted application.') :
      name === 'Skipped' ? kv('Skipped today', state.skipped) + note('Examples: a role below the minimum match score or outside your preferred location.') :
      note('Applications that need a manual step are listed here in the app. This demo has no blocked applications.'));
  }));
  reset('populated');
})();
