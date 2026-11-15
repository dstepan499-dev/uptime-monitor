// Dependency-free UI logic checks. Run: node tests/dashboard-i18n.cjs
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const html = fs.readFileSync(require('node:path').join(__dirname, '../internal/api/dashboard.html'), 'utf8');
const script = html.match(/<script>([\s\S]*?)<\/script>/)[1];

// Static contracts only; actual layout, focus and motion need browser validation.
const styles = html.match(/<style>([\s\S]*?)<\/style>/)[1];
assert.match(styles, /font-variant-numeric:\s*tabular-nums lining-nums/);
assert.match(styles, /:focus-visible\s*\{[^}]*outline:\s*2px solid/);
assert.match(styles, /@media\s*\(prefers-reduced-motion:\s*reduce\)\s*\{\s*\*,\s*\*::before,\s*\*::after\s*\{[^}]*animation:\s*none !important;[^}]*transition:\s*none !important;/);
assert.equal((html.match(/class="dashboard-surface metric-card p-5"/g) || []).length, 5);
assert.equal((html.match(/<i aria-hidden="true" class="metric-icon /g) || []).length, 5);
for (const id of ['total-sites', 'online-sites', 'offline-sites', 'paused-sites', 'avg-uptime']) {
    assert.match(html, new RegExp(`id="${id}" class="numeric `));
}

function createPage(language, saved, blockedStorage = false) {
    const elements = new Map();
    const requests = [];
    const timers = new Map();
    const listeners = {};
    let timerId = 0;
    let clock = Date.parse('2026-06-01T00:00:00Z');
    const intervals = [];
    const element = id => {
        if (!elements.has(id)) elements.set(id, {
            textContent: '', innerHTML: '', innerText: '', value: '', disabled: false,
            id, hidden: id === 'language-menu' || id === 'action-tooltip', attributes: {},
            style: {}, offsetWidth: 120, offsetHeight: 32, isConnected: true,
            getBoundingClientRect() { return {left: 950, top: 10, bottom: 50, width: 40}; },
            getAttribute(name) { return this.attributes[name]; },
            removeAttribute(name) { delete this.attributes[name]; },
            reset() { this.resetCount = (this.resetCount || 0) + 1; },
            showModal() { this.open = true; },
            close() { this.open = false; },
            classList: {
                values: new Set(),
                add(value) { this.values.add(value); },
                remove(value) { this.values.delete(value); },
                contains(value) { return this.values.has(value); },
            },
            focus() { context.document.activeElement = this; },
            contains(target) { return target === this || (id === 'language-picker' && ['language-button', 'language-en', 'language-ru'].includes(target.id)); },
            setAttribute(name, value) { this.attributes[name] = value; },
            querySelectorAll() { return []; },
        });
        return elements.get(id);
    };
    // Static text nodes, excluding comments and scripts; no HTML parser dependency.
    const markup = html.split('<script>')[0].replace(/<!--[\s\S]*?-->/g, '');
    const nodes = [...markup.matchAll(/>([^<>]+)</g)].map(match => ({
        textContent: match[1], parentElement: {closest() { return false; }},
    }));
    let index = -1;
    const context = vm.createContext({
        document: {
            body: {style: {overflow: ''}}, documentElement: {clientWidth: 1024, clientHeight: 768}, getElementById: element,
            querySelector() { return null; },
            addEventListener(type, callback) { listeners[type] = callback; },
            querySelectorAll() { return []; },
            createTreeWalker() { return {nextNode() { index++; this.currentNode = nodes[index]; return index < nodes.length; }}; },
        },
        NodeFilter: {SHOW_TEXT: 4}, navigator: {language},
        window: {addEventListener() {}, matchMedia() { return {matches: false}; }},
        localStorage: {
            getItem() { if (blockedStorage) throw new Error('blocked'); return saved; },
            setItem(_key, value) { if (blockedStorage) throw new Error('blocked'); saved = value; },
        },
        fetch(url, options) { return new Promise(resolve => requests.push({url, options, resolve})); },
        AbortController, URL, console: {error() {}},
        Date: class extends Date {
            constructor(...args) { super(...(args.length ? args : [clock])); }
            static now() { return clock; }
        },
        setTimeout(callback, delay) { const id = ++timerId; timers.set(id, {callback, delay}); return id; },
        clearTimeout(id) { timers.delete(id); }, setInterval(callback, delay) { intervals.push({callback, delay}); }, alert() {}, confirm() { return false; },
    });
    vm.runInContext(script, context);
    return {context, element, nodes, requests, listeners, timers, intervals,
        advance(ms) { clock += ms; },
        fireTimer(delay) {
            for (const [id, timer] of timers) {
                if (timer.delay === delay) { timers.delete(id); timer.callback(); return; }
            }
            throw new Error('Missing timer: ' + delay);
        },
        run: code => vm.runInContext(code, context)};
}

(async () => {
    const page = createPage('en-US', null);
    assert.equal(page.run('currentLanguage'), 'en');
    assert.equal(page.requests.length, 1);
    assert.equal(page.element('refresh-label').textContent, 'Refresh');
    assert.equal(page.element('refresh-button').classList.contains('refresh-loading'), false);
    assert.equal(page.element('refresh-button').attributes['aria-busy'], 'true');
    page.fireTimer(200);
    assert.equal(page.element('refresh-button').classList.contains('refresh-loading'), true);
    assert(page.nodes.some(node => node.textContent.trim() === 'Add website'));
    page.element('siteName').value = 'Unsaved form';
    page.run("setLanguage('ru')");
    assert.equal(page.element('siteName').value, 'Unsaved form');
    assert.equal(page.element('refresh-label').textContent, 'Обновить');
    assert.equal(page.element('refresh-button').classList.contains('refresh-loading'), true);
    assert.equal(page.requests.length, 1, 'language switching must not fetch data');
    assert.equal(page.run('fetchWebsites() === refreshPromise'), true);
    page.requests[0].resolve({ok: true, json: async () => []});
    await page.run('refreshPromise');
    assert.equal(page.element('refresh-button').classList.contains('refresh-loading'), false);
    assert.equal(page.element('refresh-button').attributes['aria-busy'], 'false');
    assert.equal(page.timers.size, 0);
    assert.match(page.element('websites-tbody').innerHTML, /Нет мониторируемых/);
    page.run("setLanguage('en')");
    assert.match(page.element('websites-tbody').innerHTML, /No websites/);
    assert.match(page.element('refresh-status').textContent, /Data updated at/);
    assert.equal(page.element('refresh-button').disabled, false);

    const fastRefresh = page.run('fetchWebsites()');
    page.requests.at(-1).resolve({ok: false, status: 500});
    await fastRefresh;
    assert.equal(page.element('refresh-button').classList.contains('refresh-loading'), false);
    assert.equal(page.element('refresh-button').disabled, false);
    assert.equal(page.timers.size, 0, 'fast or failed refresh must cancel indicator timer');
    assert.equal(page.element('refresh-button').innerHTML, '', 'refresh must not replace button markup');

    const beforeLanguageRequests = page.requests.length;
    page.run('toggleLanguageMenu()');
    assert.equal(page.element('language-menu').hidden, false);
    assert.equal(page.element('language-button').attributes['aria-expanded'], 'true');
    assert.equal(page.context.document.activeElement.id, 'language-en');
    const key = value => page.run(`handleLanguageKeydown({key: '${value}', preventDefault() {}})`);
    key('ArrowDown');
    assert.equal(page.context.document.activeElement.id, 'language-ru');
    key('ArrowUp');
    assert.equal(page.context.document.activeElement.id, 'language-en');
    key('End');
    assert.equal(page.context.document.activeElement.id, 'language-ru');
    key('Home');
    assert.equal(page.context.document.activeElement.id, 'language-en');
    page.run("selectLanguage('ru')");
    assert.equal(page.element('language-label').textContent, 'RU');
    assert.equal(page.element('language-ru').attributes['aria-checked'], 'true');
    assert.equal(page.element('language-en').attributes['aria-checked'], 'false');
    assert.equal(page.element('language-menu').hidden, true);
    assert.equal(page.context.document.activeElement.id, 'language-button');
    assert.equal(page.context.localStorage.getItem(), 'ru');
    page.run('openLanguageMenu()');
    key('Escape');
    assert.equal(page.element('language-menu').hidden, true);
    page.run('openLanguageMenu()');
    key('Tab');
    assert.equal(page.element('language-menu').hidden, true);
    page.run('openLanguageMenu()');
    page.listeners.pointerdown({target: page.element('language-en')});
    assert.equal(page.element('language-menu').hidden, false);
    page.listeners.pointerdown({target: page.element('refresh-button')});
    assert.equal(page.element('language-menu').hidden, true);
    page.run('openLanguageMenu()');
    page.listeners.focusin({target: page.element('refresh-button')});
    assert.equal(page.element('language-menu').hidden, true);
    assert.equal(page.requests.length, beforeLanguageRequests, 'menu must not fetch data');
    page.run("setLanguage('en')");

    page.run(`lastSites = [{id: 1, is_active: true, name: '<script>user</script>', url: 'https://example.com', last_status_code: 200,
        last_checked_at: '2026-01-01T00:00:00Z', ssl_expires_at: '2028-01-01T00:00:00Z', stats: {total_checks: 200, uptime_percentage: 99.5, avg_response_ms: 123}}]; setLanguage('en');`);
    assert.match(page.element('websites-tbody').innerHTML, /99\.5%/);
    assert.match(page.element('websites-tbody').innerHTML, /class="numeric numeric-cell [^"]*">99\.5%/);
    assert.match(page.element('websites-tbody').innerHTML, /class="numeric numeric-cell [^"]*">123 ms/);
    assert.match(page.element('websites-tbody').innerHTML, /&lt;script&gt;user/);
    page.run("setLanguage('ru')");
    assert.match(page.element('websites-tbody').innerHTML, /99,5%/);
    page.run("showCheckFeedback('Проверка завершена: HTTP {code}, отклик {time} {unit}.', {code: 200, time: 125, unit: 'мс'}); setLanguage('en');");
    assert.match(page.element('check-feedback').textContent, /Check completed: HTTP 200, response 125 ms/);
    page.run("showCheckFeedback('Проверка завершена с ошибкой: {error}.', {error: 'A check is already running for this website'}); setLanguage('ru');");
    assert.match(page.element('check-feedback').textContent, /Проверка этого сайта уже выполняется/);
    page.run("logsState = {name: '<user>', logs: [], error: false}; setLanguage('en');");
    assert.equal(page.element('logsModalTitle').textContent, 'Check history: <user>');
    assert.match(page.element('logs-tbody').innerHTML, /No check history/);
    page.run(`logsState.logs = [{checked_at: '2026-01-01T00:00:00Z', is_successful: true, status_code: 200, response_time_ms: 125}]; renderLogs();`);
    assert.match(page.element('logs-tbody').innerHTML, /class="numeric numeric-cell [^"]*">125 ms/);
    page.run("logsState.error = true; setLanguage('ru');");
    assert.match(page.element('logs-tbody').innerHTML, /Ошибка загрузки логов/);
    page.run("refreshError = new Error('HTTP 401'); setLanguage('en');");
    assert.match(page.element('refresh-status').textContent, /Authentication required/);
    assert.equal(page.run('Object.keys(russianOverrides).every(key => Object.hasOwn(english, key))'), true);
    assert.equal(createPage('ru-RU', null, true).run('currentLanguage'), 'ru');
    assert.equal(createPage('ru-RU', 'en').run('currentLanguage'), 'en');
    assert.equal(createPage('fr-FR', 'invalid').run('currentLanguage'), 'en');
    page.run(`lastSites.push({id: 2, is_active: false, name: 'Paused', url: 'https://example.org', last_status_code: 500}); setLanguage('en');`);
    assert.equal(page.element('online-sites').innerText, '1');
    assert.equal(page.element('offline-sites').innerText, '0');
    assert.equal(page.element('paused-sites').innerText, '1');
    assert.match(page.element('websites-tbody').innerHTML, /Resume monitoring/);
    assert.match(page.element('websites-tbody').innerHTML, /triggerCheck\(2\)/);
    const pause = page.run('setMonitoring(1, false)');
    const mutation = page.requests.at(-1);
    assert.equal(mutation.url, '/api/v1/websites/1/monitoring');
    assert.equal(mutation.options.method, 'PATCH');
    assert.equal(mutation.options.body, '{"is_active":false}');
    const count = page.requests.length;
    await page.run('setMonitoring(1, false)');
    assert.equal(page.requests.length, count, 'duplicate mutation blocked');
    mutation.resolve({ok: true});
    await new Promise(resolve => setImmediate(resolve));
    page.requests.at(-1).resolve({ok: true, json: async () => [{id: 1, is_active: false, name: 'Paused', url: 'https://example.com'}]});
    await pause;
    assert.equal(page.element('paused-sites').innerText, '1');
    assert.equal(page.element('online-sites').innerText, '0');
    page.run("setLanguage('ru')");
    assert.match(page.element('websites-tbody').innerHTML, /Возобновить/);
    assert.match(page.element('check-feedback').textContent, /Мониторинг приостановлен/);
    const failed = page.run('setMonitoring(1, true)');
    page.requests.at(-1).resolve({ok: false, status: 500});
    await failed;
    assert.equal(page.run('lastSites[0].is_active'), false);
    assert.equal(page.run('pendingMonitoring.size'), 0);
    assert.match(page.element('check-feedback').textContent, /Не удалось изменить мониторинг/);
    // Fixed clock: classification must not depend on rounded display days.
    const now = Date.parse('2026-06-01T00:00:00Z');
    const day = 86400000;
    for (const [remaining, expected] of [
        [30 * day + 1, 'healthy'], [30 * day, 'warning'], [30 * day - 1, 'warning'],
        [7 * day + 1, 'warning'], [7 * day, 'warning'], [7 * day - 1, 'critical'],
        [day, 'critical'], [day - 1, 'critical'], [1, 'critical'], [0, 'expired'], [-1, 'expired'],
    ]) {
        const value = new Date(now + remaining).toISOString();
        assert.equal(page.run(`sslState(${JSON.stringify(value)}, ${now}).status`), expected);
    }
    for (const value of [null, undefined, '', ' ', 'invalid', 0]) {
        assert.equal(page.run(`sslState(${JSON.stringify(value)}, ${now}).status`), 'unknown');
    }
    for (const language of ['en', 'ru']) {
        page.run(`setLanguage('${language}')`);
        const badge = remaining => page.run(`renderSslBadge('${new Date(now + remaining).toISOString()}', ${now})`);
        assert.match(badge(31 * day), /text-emerald-400/);
        assert.match(badge(30 * day), /text-amber-400/);
        assert.match(badge(6 * day), /text-rose-400/);
        assert.match(badge(1), language === 'en' ? /Less than a day/ : /Меньше суток/);
        assert.match(badge(0), language === 'en' ? /Expired/ : /Истёк/);
        assert.match(page.run('renderSslBadge(null)'), language === 'en' ? /No data/ : /Нет данных/);
    }

    page.run(`lastSites = [
        {id: 1, is_active: true, name: 'New', url: 'https://example.com', stats: {total_checks: 0, uptime_percentage: 100, avg_response_ms: 0}},
        {id: 2, is_active: true, name: 'Network error', url: 'https://example.com', last_checked_at: '2026-01-01T00:00:00Z', last_status_code: null, stats: {total_checks: 1, uptime_percentage: 0, avg_response_ms: 0}},
        {id: 3, is_active: true, name: 'Redirect', url: 'https://example.com', last_checked_at: '2026-01-01T00:00:00Z', last_status_code: 302, stats: {total_checks: 100, uptime_percentage: 100, avg_response_ms: 20}},
        {id: 4, is_active: false, name: 'Paused', url: 'https://example.com', stats: {total_checks: 2, uptime_percentage: 50, avg_response_ms: 50}},
        {id: 5, is_active: true, name: 'HTTP error', url: 'https://example.com', last_checked_at: '2026-01-01T00:00:00Z', last_status_code: 500},
        {id: 6, is_active: true, name: 'Invalid date', url: 'https://example.com', last_checked_at: 'invalid', last_status_code: 200}
    ]; setLanguage('en');`);
    assert.equal(page.element('online-sites').innerText, '1');
    assert.equal(page.element('offline-sites').innerText, '2');
    assert.equal(page.element('paused-sites').innerText, '1');
    assert.equal(page.element('total-sites').innerText, '6');
    assert.equal(page.element('avg-uptime').innerText, '50.0%', 'unweighted mean includes paused history, excludes missing history');
    let rows = page.element('websites-tbody').innerHTML.split('<tr').slice(1);
    assert.match(rows[0], /Not checked yet/);
    assert.doesNotMatch(rows[0], /100\.0%|0 ms|DOWN/);
    assert.match(rows[1], /DOWN/);
    assert.match(rows[1], /0\.0%/);
    assert.match(rows[1], /0 ms/);
    assert.match(rows[2], /Last check:/);
    assert.match(rows[3], /Paused/);
    assert.match(rows[4], /500/);
    assert.match(rows[5], /Not checked yet/);
    assert.doesNotMatch(page.element('websites-tbody').innerHTML, /Invalid Date|NaN/);
    page.run("setLanguage('ru')");
    assert.equal(page.element('avg-uptime').innerText, '50,0%');
    assert.match(page.element('websites-tbody').innerHTML, /Проверок ещё не было/);
    assert.match(page.element('websites-tbody').innerHTML, /Последняя проверка:/);
    page.run('renderWebsites([{id: 1, is_active: true, stats: {total_checks: 0, uptime_percentage: 100}}])');
    assert.equal(page.element('avg-uptime').innerText, '—');
    page.run('renderWebsites([])');
    assert.equal(page.element('avg-uptime').innerText, '—');
    assert.equal(page.element('offline-sites').innerText, '0');
    // Tooltips live outside the scrolling table and use accessible button names.
    assert.match(html, /id="action-tooltip" class="action-tooltip" role="tooltip" hidden/);
    assert.match(styles, /\.action-tooltip\s*\{\s*position: fixed/);
    const action = page.element('test-action');
    action.setAttribute('aria-label', 'Check now');
    page.context.testAction = action;
    page.run('queueActionTooltip(testAction)');
    assert.equal(page.element('action-tooltip').hidden, true, 'tooltip waits before appearing');
    page.fireTimer(300);
    assert.equal(page.element('action-tooltip').textContent, 'Check now');
    assert.equal(page.element('action-tooltip').hidden, false);
    assert.equal(action.attributes['aria-describedby'], 'action-tooltip');
    assert.equal(page.element('action-tooltip').style.left, '896px', 'clamp to right edge');
    assert.equal(page.element('action-tooltip').style.top, '58px', 'place below near top edge');
    page.listeners.keydown({key: 'Escape'});
    assert.equal(page.element('action-tooltip').hidden, true);
    assert.equal(action.attributes['aria-describedby'], undefined);
    page.run('queueActionTooltip(testAction); hideActionTooltip()');
    assert.equal(page.timers.size, 0, 'dismissal cancels pending tooltip');
    action.disabled = true;
    page.run('queueActionTooltip(testAction)');
    assert.equal(page.timers.size, 0, 'disabled buttons do not show stale hints');
    action.disabled = false;
    action.isConnected = false;
    page.run('queueActionTooltip(testAction)');
    page.fireTimer(300);
    assert.equal(page.element('action-tooltip').hidden, true);
    action.isConnected = true;
    page.run('queueActionTooltip(testAction)');
    page.fireTimer(300);
    page.run('renderWebsites([])');
    assert.equal(page.element('action-tooltip').hidden, true, 'rerender dismisses tooltip');
    page.run("lastSites = [{id: 1, is_active: true}]; setLanguage('en');");
    let actionsMarkup = page.element('websites-tbody').innerHTML;
    assert.equal((actionsMarkup.match(/class="action-button(?: action-button-danger)?"/g) || []).length, 4);
    assert.match(actionsMarkup, /aria-label="Check now"/);
    assert.doesNotMatch(actionsMarkup, /title=/, 'avoid competing native tooltips');
    page.run("setLanguage('ru')");
    assert.match(page.element('websites-tbody').innerHTML, /aria-label="Проверить сейчас"/);
    assert.doesNotMatch(script, /\balert\(/, 'mutations report errors in the UI');
    page.element('siteName').value = 'Keep this name';
    page.element('siteUrl').value = 'https://example.com';
    page.run('openModal()');
    const adding = page.run('submitNewSite({preventDefault() {}})');
    const addRequest = page.requests.at(-1);
    assert.equal(addRequest.options.method, 'POST');
    assert.equal(page.element('add-submit').disabled, true);
    assert.equal(page.element('siteName').disabled, true);
    const addCount = page.requests.length;
    await page.run('submitNewSite({preventDefault() {}})');
    assert.equal(page.requests.length, addCount);
    page.run("setLanguage('en'); closeModal()");
    assert.equal(page.element('add-label').textContent, 'Adding…');
    addRequest.resolve({ok: false, status: 429});
    await adding;
    assert.match(page.element('add-error').textContent, /Too many requests/);
    assert.equal(page.element('siteName').value, 'Keep this name');
    assert.equal(page.element('add-submit').disabled, false);
    page.run("setLanguage('ru')");
    assert.match(page.element('add-error').textContent, /Слишком много запросов/);
    const added = page.run('submitNewSite({preventDefault() {}})');
    page.requests.at(-1).resolve({ok: true});
    await new Promise(resolve => setImmediate(resolve));
    page.requests.at(-1).resolve({ok: false, status: 500});
    await added;
    page.fireTimer(160);
    assert.equal(page.element('addSiteForm').resetCount, 1);
    assert.equal(page.element('addModal').classList.contains('hidden'), true);
    assert.equal(page.element('check-feedback').attributes['data-kind'], 'success');
    assert.match(page.element('refresh-status').textContent, /500/, 'refresh failure does not erase mutation success');
    assert.equal(page.run('addingSite'), false);

    page.context.confirm = () => true;
    page.run("lastSites = [{id: 1, is_active: true, name: 'Delete me'}]; setLanguage('en')");
    page.run('deleteSite(1)');
    assert.equal(page.element('deleteModal').open, true);
    assert.match(page.element('delete-description').textContent, /Delete me/);
    assert.equal(page.context.document.activeElement.id, 'delete-cancel');
    const deleting = page.run('confirmDeleteSite()');
    const deleteRequest = page.requests.at(-1);
    assert.equal(deleteRequest.options.method, 'DELETE');
    const deleteCount = page.requests.length;
    await page.run('deleteSite(1); setMonitoring(1, false); triggerCheck(1)');
    assert.equal(page.requests.length, deleteCount, 'all conflicting mutations blocked while deleting');
    assert.match(page.element('websites-tbody').innerHTML, /aria-busy="true" aria-label="Deleting…" disabled/);
    page.run("setLanguage('ru')");
    assert.match(page.element('websites-tbody').innerHTML, /Удаление…/);
    deleteRequest.resolve({ok: false, status: 500});
    await deleting;
    assert.equal(page.run('pendingDeletes.size'), 0);
    assert.equal(page.run('lastSites.length'), 1);
    assert.equal(page.element('check-feedback').attributes['data-kind'], 'error');
    assert.match(page.element('check-feedback').textContent, /Не удалось удалить/);
    assert.equal(page.element('deleteModal').open, true, 'failed delete keeps confirmation open');
    assert.match(page.element('delete-error').textContent, /Не удалось удалить/);
    const deleted = page.run('confirmDeleteSite()');
    page.requests.at(-1).resolve({ok: true});
    await new Promise(resolve => setImmediate(resolve));
    page.requests.at(-1).resolve({ok: false, status: 500});
    await deleted;
    page.fireTimer(160);
    assert.equal(page.run('lastSites.length'), 0);
    assert.equal(page.run('pendingDeletes.size'), 0);
    assert.match(page.element('check-feedback').textContent, /Сайт удалён/);
    assert.equal(page.element('check-feedback').attributes['data-kind'], 'success');
    const scheduled = createPage('en-US', null);
    assert.match(scheduled.element('refresh-countdown').textContent, /Loading data/);
    scheduled.requests[0].resolve({ok: false, status: 500});
    await scheduled.run('refreshPromise');
    assert.match(scheduled.element('refresh-status').textContent, /No data is available yet/);
    assert.doesNotMatch(scheduled.element('refresh-status').textContent, /Previously loaded/);
    assert.match(scheduled.element('refresh-countdown').textContent, /15 s/);
    assert.equal(scheduled.element('refresh-progress').style.transform, 'scaleX(1)');
    assert.equal(scheduled.intervals.length, 1);
    assert.equal(scheduled.intervals[0].delay, 1000);
    scheduled.advance(5000);
    scheduled.run('refreshTick()');
    assert.match(scheduled.element('refresh-countdown').textContent, /10 s/);
    assert.equal(scheduled.requests.length, 1, 'UI tick must not fetch before deadline');
    const manual = scheduled.run('fetchWebsites()');
    scheduled.advance(2000);
    scheduled.run('refreshTick(); refreshTick()');
    assert.equal(scheduled.requests.length, 2, 'busy ticks do not overlap manual fetch');
    scheduled.requests.at(-1).resolve({ok: true, json: async () => []});
    await manual;
    assert.match(scheduled.element('refresh-status').textContent, /Data updated at/);
    assert.match(scheduled.element('refresh-countdown').textContent, /15 s/);
    scheduled.advance(14999);
    scheduled.run('refreshTick()');
    assert.equal(scheduled.requests.length, 2);
    scheduled.context.document.hidden = true;
    scheduled.advance(60000);
    scheduled.run('refreshTick()');
    assert.equal(scheduled.requests.length, 2, 'hidden tab waits until visible');
    scheduled.context.document.hidden = false;
    scheduled.listeners.visibilitychange();
    scheduled.listeners.visibilitychange();
    assert.equal(scheduled.requests.length, 3, 'returning triggers one request, not catch-up burst');
    scheduled.run("setLanguage('ru')");
    assert.match(scheduled.element('refresh-countdown').textContent, /Загрузка данных/);
    scheduled.requests.at(-1).resolve({ok: false, status: 500});
    await scheduled.run('refreshPromise');
    assert.match(scheduled.element('refresh-status').textContent, /Данные обновлены в/);
    assert.match(scheduled.element('refresh-status').textContent, /Ранее загруженные данные/);
    assert.match(scheduled.element('refresh-countdown').textContent, /15 с/);
    assert.equal(scheduled.element('refresh-progress').style.transform, 'scaleX(1)');
    assert.match(html, /id="refresh-countdown"[^>]*aria-live="off"/);
    assert.doesNotMatch(script, /\bconfirm\(/);
    for (const id of ['addModal', 'logsModal', 'deleteModal']) {
        assert.match(html, new RegExp(`<dialog id="${id}"[^>]*aria-labelledby=`));
    }
    const modals = createPage('en-US', null);
    const opener = modals.element('opener');
    opener.focus();
    modals.run('openModal()');
    assert.equal(modals.element('addModal').open, true);
    assert.equal(modals.context.document.body.style.overflow, 'hidden');
    assert.equal(modals.context.document.activeElement.id, 'siteName');
    modals.run('addingSite = true; closeModal()');
    assert.equal(modals.element('addModal').open, true, 'busy form cannot close');
    modals.run('addingSite = false; closeModal()');
    assert.equal(modals.element('addModal').open, true, 'leave animation completes before close');
    modals.fireTimer(160);
    assert.equal(modals.element('addModal').open, false);
    assert.equal(modals.context.document.body.style.overflow, '');
    assert.equal(modals.context.document.activeElement, opener);
    modals.context.window.matchMedia = () => ({matches: true});
    modals.run('openModal(); closeModal()');
    assert.equal(modals.element('addModal').open, false, 'reduced motion closes immediately');
    modals.run("lastSites = [{id: 99, name: '<unsafe>', is_active: true}]; deleteSite(99)");
    assert.match(modals.element('delete-description').textContent, /<unsafe>/);
    const beforeCancel = modals.requests.length;
    modals.run('closeDeleteModal()');
    assert.equal(modals.requests.length, beforeCancel, 'cancel never sends DELETE');
    assert.equal(modals.element('deleteModal').open, false);
    modals.run("showDialog('logsModal', 'logs-close')");
    const outsideEvent = {target: modals.element('logsModal'), currentTarget: modals.element('logsModal'), button: 0, isPrimary: true, pointerId: 7};
    modals.context.outsideEvent = outsideEvent;
    modals.context.insideEvent = {...outsideEvent, target: modals.element('logs-tbody')};
    modals.run('startLogsOutsidePress(insideEvent); finishLogsOutsidePress(insideEvent)');
    assert.equal(modals.element('logsModal').open, true, 'inside clicks do not dismiss history');
    modals.run('startLogsOutsidePress(insideEvent); finishLogsOutsidePress(outsideEvent)');
    assert.equal(modals.element('logsModal').open, true, 'selection dragged outside does not dismiss history');
    modals.run('startLogsOutsidePress(outsideEvent); finishLogsOutsidePress(insideEvent)');
    assert.equal(modals.element('logsModal').open, true, 'press outside released inside does not dismiss history');
    modals.run('startLogsOutsidePress(outsideEvent); logsOutsidePointer = null; finishLogsOutsidePress(outsideEvent)');
    assert.equal(modals.element('logsModal').open, true, 'cancelled pointer does not dismiss history');
    modals.run('startLogsOutsidePress({...outsideEvent, button: 2}); finishLogsOutsidePress(outsideEvent)');
    assert.equal(modals.element('logsModal').open, true, 'right click does not dismiss history');
    modals.context.window.matchMedia = () => ({matches: false});
    modals.run('startLogsOutsidePress(outsideEvent); finishLogsOutsidePress(outsideEvent)');
    assert.equal(modals.element('logsModal').open, true, 'outside dismissal preserves closing animation');
    modals.fireTimer(160);
    assert.equal(modals.element('logsModal').open, false);
    assert.equal(modals.context.document.body.style.overflow, '');
    for (const mode of ['add', 'register', 'login']) {
        const forms = createPage('en-US', null);
        const id = mode === 'add' ? 'addModal' : 'authModal';
        assert.match(html, new RegExp(`<dialog id="${id}"[^>]*onpointerdown="startDialogOutsidePress\\(event\\)"[^>]*onpointerup="finishDialogOutsidePress\\(event\\)"[^>]*onpointercancel="dialogOutsidePress = null"`));
        forms.run('accountState = {user: {guest: true}, import_available: false}');
        forms.element('form-opener').focus();
        forms.run(mode === 'add' ? 'openModal()' : `openAuth('${mode}')`);
        forms.element('auth-password').value = 'secret-password';
        forms.context.outsideEvent = {target: forms.element(id), currentTarget: forms.element(id), button: 0, isPrimary: true, pointerId: 12};
        forms.context.insideEvent = {...forms.context.outsideEvent, target: forms.element(mode === 'add' ? 'siteName' : 'auth-email')};
        for (const gesture of [
            'startDialogOutsidePress(insideEvent); finishDialogOutsidePress(insideEvent)',
            'startDialogOutsidePress(insideEvent); finishDialogOutsidePress(outsideEvent)',
            'startDialogOutsidePress(outsideEvent); finishDialogOutsidePress(insideEvent)',
            'startDialogOutsidePress(outsideEvent); dialogOutsidePress = null; finishDialogOutsidePress(outsideEvent)',
            'startDialogOutsidePress({...outsideEvent, button: 2}); finishDialogOutsidePress(outsideEvent)',
            'startDialogOutsidePress({...outsideEvent, isPrimary: false}); finishDialogOutsidePress(outsideEvent)',
            'startDialogOutsidePress(outsideEvent); finishDialogOutsidePress({...outsideEvent, pointerId: 13})',
        ]) {
            forms.run(gesture);
            assert.equal(forms.element(id).classList.contains('modal-closing'), false, `${mode}: invalid outside gesture must not close`);
        }
        const pending = mode === 'add' ? 'addingSite' : 'authPending';
        forms.run(`${pending} = true; startDialogOutsidePress(outsideEvent); finishDialogOutsidePress(outsideEvent)`);
        assert.equal(forms.element(id).classList.contains('modal-closing'), false, `${mode}: pending form cannot close`);
        forms.run(`${pending} = false; startDialogOutsidePress(outsideEvent); finishDialogOutsidePress(outsideEvent)`);
        assert.equal(forms.element(id).classList.contains('modal-closing'), true, `${mode}: outside click starts closing animation`);
        if (mode !== 'add') assert.equal(forms.element('auth-password').value, '', 'closing auth clears password');
        forms.fireTimer(160);
        assert.equal(forms.element(id).open, false);
        assert.equal(forms.context.document.body.style.overflow, '');
        assert.equal(forms.context.document.activeElement.id, 'form-opener');
        forms.context.window.matchMedia = () => ({matches: true});
        forms.run(mode === 'add' ? 'openModal()' : `openAuth('${mode}')`);
        forms.run('finishDialogOutsidePress(outsideEvent)');
        assert.equal(forms.element(id).open, true, 'reopening clears outside press state');
        forms.run('startDialogOutsidePress(outsideEvent); finishDialogOutsidePress(outsideEvent)');
        assert.equal(forms.element(id).open, false, 'reduced motion closes immediately');
    }
    const pulses = createPage('en-US', null);
    const checkedSite = time => ({id: 1, is_active: true, last_status_code: 200, last_checked_at: time});
    async function loadPulseSites(sites) {
        const pending = pulses.run('fetchWebsites()');
        pulses.requests.at(-1).resolve({ok: true, json: async () => sites});
        await pending;
    }
    const initialTime = '2026-06-01T00:00:00Z';
    const nextTime = '2026-06-01T00:01:00Z';
    await loadPulseSites([checkedSite(initialTime)]);
    assert.doesNotMatch(pulses.element('websites-tbody').innerHTML, /online-dot-result|animate-pulse/);
    await loadPulseSites([checkedSite(nextTime)]);
    assert.match(pulses.element('websites-tbody').innerHTML, /online-dot-result/);
    pulses.advance(350);
    pulses.run("setLanguage('ru')");
    assert.match(pulses.element('websites-tbody').innerHTML, /--result-delay: -350ms/, 'language change resumes phase');
    await loadPulseSites([checkedSite(nextTime)]);
    assert.match(pulses.element('websites-tbody').innerHTML, /--result-delay: -350ms/, 'same data must not restart pulse');
    pulses.advance(550);
    pulses.run('renderWebsites(lastSites)');
    assert.doesNotMatch(pulses.element('websites-tbody').innerHTML, /online-dot-result/);
    await loadPulseSites([checkedSite(nextTime)]);
    assert.doesNotMatch(pulses.element('websites-tbody').innerHTML, /online-dot-result/);
    await loadPulseSites([{...checkedSite('2026-06-01T00:02:00Z'), last_status_code: 500}]);
    assert.equal(pulses.run('resultPulses.size'), 0, 'failed check does not pulse');
    await loadPulseSites([checkedSite('2026-06-01T00:03:00Z')]);
    assert.match(pulses.element('websites-tbody').innerHTML, /online-dot-result/, 'recovery pulses');
    await loadPulseSites([{...checkedSite('2026-06-01T00:04:00Z'), is_active: false}]);
    assert.equal(pulses.run('resultPulses.size'), 0, 'paused sites do not pulse');
    pulses.context.window.matchMedia = () => ({matches: true});
    await loadPulseSites([checkedSite('2026-06-01T00:05:00Z')]);
    assert.equal(pulses.run('resultPulses.size'), 0, 'reduced motion suppresses pulse');
    pulses.context.window.matchMedia = () => ({matches: false});
    await loadPulseSites([checkedSite('2026-06-01T00:04:00Z')]);
    assert.equal(pulses.run('resultPulses.size'), 0, 'older timestamps do not pulse');
    await loadPulseSites([]);
    assert.equal(pulses.run('observedChecks.size'), 0, 'removed sites release state');
    await loadPulseSites([checkedSite(nextTime)]);
    assert.equal(pulses.run('resultPulses.size'), 0, 'newly seen sites do not pulse');
    await loadPulseSites([{...checkedSite(null)}]);
    await loadPulseSites([checkedSite('2026-06-01T00:06:00Z')]);
    assert.match(pulses.element('websites-tbody').innerHTML, /online-dot-result/, 'first result for previously pending site pulses');
    assert.match(styles, /\.online-dot-result::after \{ display: none; \}/);
    const contentPage = createPage('en-US', null);
    contentPage.run(`renderWebsites([{id: 1, name: 'Broken content', url: 'https://example.com', is_active: true,
        last_checked_at: '2026-06-01T00:00:00Z', last_status_code: 200, last_successful: false}])`);
    assert.equal(contentPage.element('online-sites').innerText, '0');
    assert.equal(contentPage.element('offline-sites').innerText, '1');
    assert.match(contentPage.element('websites-tbody').innerHTML, /DOWN · HTTP 200/);
    contentPage.run(`lastSites = [{id: 1, name: 'Suspected failure', url: 'https://example.com', is_active: true,
        last_checked_at: '2026-06-01T00:00:00Z', last_status_code: 200, last_successful: true, confirming: true}]; setLanguage('en')`);
    assert.match(contentPage.element('websites-tbody').innerHTML, /Confirming failure/);
    assert.equal(contentPage.element('online-sites').innerText, '0');
    assert.equal(contentPage.element('offline-sites').innerText, '0');
    contentPage.run("setLanguage('ru')");
    assert.match(contentPage.element('websites-tbody').innerHTML, /Перепроверка/);
    contentPage.run(`logsState = {name: 'Content', error: false, logs: [{checked_at: '2026-06-01T00:00:00Z',
        status_code: 200, is_successful: false, is_confirmation: true, response_time_ms: 10, error_message: '<unsafe>'}]}; renderLogs()`);
    assert.match(contentPage.element('logs-tbody').innerHTML, /Контрольная проверка/);
    assert.match(contentPage.element('logs-tbody').innerHTML, /&lt;unsafe&gt;/);
    contentPage.element('siteRequiredKeyword').value = 'Каталог';
    contentPage.element('siteForbiddenKeyword').value = 'Database error';
    const contentSubmit = contentPage.run('submitNewSite({preventDefault() {}})');
    const contentBody = JSON.parse(contentPage.requests.at(-1).options.body);
    assert.equal(contentBody.required_keyword, 'Каталог');
    assert.equal(contentBody.forbidden_keyword, 'Database error');
    assert.equal(contentPage.element('siteRequiredKeyword').disabled, true);
    contentPage.requests.at(-1).resolve({ok: false, status: 400});
    await contentSubmit;
    assert.equal(contentPage.element('siteRequiredKeyword').disabled, false);
    assert.equal(contentPage.element('siteForbiddenKeyword').value, 'Database error');
    const chart = createPage('en-US', null);
    chart.run(`logsState = {name: 'Chart', error: false, logs: [
        {checked_at: '2026-06-01T00:03:00Z', is_successful: true, status_code: 200, response_time_ms: 100},
        {checked_at: '2026-06-01T00:02:00Z', is_successful: false, response_time_ms: 0, error_message: '<img src=x onerror=bad()>'},
        {checked_at: '2026-06-01T00:01:00Z', is_successful: true, status_code: 200, response_time_ms: 50},
        {checked_at: '2026-06-01T00:00:00Z', is_successful: true, status_code: 200, response_time_ms: 0}
    ]}; renderLogs();`);
    assert.equal(chart.run('logsState.chart.points[0].index'), 3, 'chronological chart without changing table order');
    assert.equal(chart.run('logsState.logs[0].response_time_ms'), 100);
    assert.equal(chart.run('logsState.chart.segments.length'), 2, 'failure breaks line');
    assert.equal(chart.run('logsState.chart.points[2].response'), null, 'failed zero is not plotted as zero');
    assert.equal(chart.run('logsState.chart.points[0].response'), 0, 'successful zero remains valid');
    assert.equal(chart.run('logsState.chart.points[2].y'), 194, 'errors have separate lane');
    assert.equal((chart.element('history-chart').innerHTML.match(/data-history-line=/g) || []).length, 1);
    assert.match(chart.element('history-chart-detail').textContent, /100 ms/);
    chart.run('selectHistoryPoint(1)');
    assert.match(chart.element('history-chart-detail').textContent, /Error, Response time unavailable, ERR/);
    assert.match(chart.element('history-chart-detail').textContent, /<img/);
    assert.doesNotMatch(chart.element('history-chart').innerHTML, /<img/);
    chart.run("setLanguage('ru')");
    assert.equal(chart.run('logsState.selectedIndex'), 1, 'selection survives localization');
    assert.match(chart.element('history-chart-detail').textContent, /Отклик недоступен/);
    chart.run("historyPointKeydown({key: 'Home', preventDefault() {}}, 1)");
    assert.equal(chart.run('logsState.selectedIndex'), 3);
    assert.equal(chart.context.document.activeElement.id, 'history-point-3');
    chart.run("historyPointKeydown({key: 'ArrowRight', preventDefault() {}}, 3)");
    assert.equal(chart.run('logsState.selectedIndex'), 2);
    chart.run("historyPointKeydown({key: 'End', preventDefault() {}}, 2)");
    assert.equal(chart.run('logsState.selectedIndex'), 0);
    chart.run("logsState.logs = [{checked_at: '2026-06-01T00:00:00Z', is_successful: true, response_time_ms: 0}]; renderLogs()");
    assert.equal(chart.run('logsState.chart.points[0].x'), 342, 'single point centered');
    assert.doesNotMatch(chart.element('history-chart').innerHTML, /NaN|Infinity/);
    chart.run("logsState.logs.push({...logsState.logs[0], response_time_ms: 50}); renderLogs()");
    assert.doesNotMatch(chart.element('history-chart').innerHTML, /NaN|Infinity/);
    chart.run("logsState.logs = [{checked_at: 'bad', is_successful: true, response_time_ms: 10}]; setLanguage('en')");
    assert.match(chart.element('history-chart').innerHTML, /No valid timestamps/);
    chart.run("logsState.logs = [{checked_at: '2026-06-01T00:00:00Z', is_successful: false, response_time_ms: 0}]; renderLogs()");
    assert.match(chart.element('history-chart').innerHTML, /No successful checks/);
    assert.doesNotMatch(chart.element('history-chart').innerHTML, /data-history-line=/);
    chart.run('logsState.logs = []; renderLogs()');
    assert.match(chart.element('history-chart').innerHTML, /No check history/);
    assert.equal(chart.element('history-chart-detail').textContent, '');
    chart.run('logsState.logs = null; renderLogs()');
    assert.match(chart.element('history-chart').innerHTML, /Loading/);
    chart.run('logsState.error = true; renderLogs()');
    assert.match(chart.element('history-chart').innerHTML, /Could not load check history/);
    const auth = createPage('en-US', null);
    assert.equal(auth.element('account-login').disabled, true);
    auth.requests[0].resolve({ok: true, headers: {get() { return JSON.stringify({user: {guest: true}, import_available: false}); }}, json: async () => []});
    await auth.run('refreshPromise');
    assert.equal(auth.element('account-login').disabled, false);
    assert.match(auth.element('account-status').textContent, /Guest mode/);
    auth.run("openAuth('register')");
    assert.equal(auth.element('auth-title').textContent, 'Create account');
    assert.equal(auth.element('auth-password').attributes.autocomplete, 'new-password');
    auth.element('auth-email').value = 'user@example.com';
    auth.element('auth-password').value = 'long-test-password';
    const submit = auth.run('submitAuth({preventDefault() {}})');
    assert.equal(auth.element('auth-submit').disabled, true);
    const authCount = auth.requests.length;
    await auth.run('submitAuth({preventDefault() {}})');
    assert.equal(auth.requests.length, authCount, 'duplicate auth blocked');
    auth.requests.at(-1).resolve({ok: false, status: 409, json: async () => ({error: 'An account with this email already exists. Please sign in.', code: 'email_exists'})});
    await submit;
    assert.match(auth.element('auth-error').textContent, /An account with this email already exists/);
    assert.equal(auth.element('auth-switch-login').hidden, false);
    assert.equal(auth.element('auth-submit').disabled, false);
    auth.run("setLanguage('ru')");
    assert.equal(auth.element('auth-title').textContent, 'Создать аккаунт');
    assert.equal(auth.element('auth-error').textContent, 'Аккаунт с таким email уже существует. Войдите в него.');
    auth.run('switchAuthToLogin()');
    assert.equal(auth.element('auth-title').textContent, 'Войти');
    assert.equal(auth.element('auth-email').value, 'user@example.com');
    assert.equal(auth.element('auth-password').value, '');
    assert.equal(auth.element('auth-password').attributes.autocomplete, 'current-password');
    assert.equal(auth.element('auth-switch-login').hidden, true);
    assert.equal(auth.element('auth-error').textContent, '');
    assert.equal(auth.context.document.activeElement.id, 'auth-password');
    auth.run("authMode='register'; authError=new Error('Could not create account. Please try again later.'); renderAccount()");
    assert.equal(auth.element('auth-switch-login').hidden, true);
    assert.equal(auth.element('auth-error').textContent, 'Не удалось создать аккаунт. Попробуйте позже.');
    assert.match(styles, /#account-login:active:not\(:disabled\), #account-register:active:not\(:disabled\), #account-import:active:not\(:disabled\), #account-logout:active:not\(:disabled\) \{ transform: scale\(0\.98\)/);
    assert.match(styles, /@media \(prefers-reduced-motion: reduce\)\s*\{\s*#account-login, #account-register, #account-import, #account-logout \{ transform: none !important;/);
    for (const id of ['account-import', 'account-logout']) {
        assert.match(styles, new RegExp(`#${id}:hover:not\\(:disabled\\) \\{[^}]*transform: translateY\\(-2px\\)`));
        assert.match(styles, new RegExp(`#${id}:focus-visible:not\\(:disabled\\) \\{[^}]*box-shadow:`));
    }
    auth.run('accountState = {user: {guest: false, email: "<img onerror=bad()>"}, import_available: true}; renderAccount()');
    assert.equal(auth.element('account-login').hidden, true);
    assert.equal(auth.element('account-logout').hidden, false);
    assert.equal(auth.element('account-import').hidden, false);
    assert.match(auth.element('account-status').textContent, /<img/);
    let reloads = 0;
    auth.context.window.location = {reload() { reloads++; }};
    const importing = auth.run("accountAction('import')");
    assert.equal(auth.requests.at(-1).url, '/api/v1/auth/import');
    auth.requests.at(-1).resolve({ok: true, json: async () => ({ok: true})});
    await importing;
    assert.equal(reloads, 1);
    console.log('Dashboard UI, auth, mutations, scheduling, modals, pulses and history-chart tests passed');
})().catch(error => { console.error(error); process.exitCode = 1; });