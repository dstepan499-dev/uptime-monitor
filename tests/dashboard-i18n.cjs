// Dependency-free UI logic checks. Run: node tests/dashboard-i18n.cjs
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const html = fs.readFileSync(require('node:path').join(__dirname, '../internal/api/dashboard.html'), 'utf8');
const script = html.match(/<script>([\s\S]*?)<\/script>/)[1];

function createPage(language, saved, blockedStorage = false) {
    const elements = new Map();
    const requests = [];
    const element = id => {
        if (!elements.has(id)) elements.set(id, {
            textContent: '', innerHTML: '', innerText: '', value: '', disabled: false,
            attributes: {}, classList: {add() {}, remove() {}},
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
            body: {}, documentElement: {}, getElementById: element,
            querySelectorAll() { return []; },
            createTreeWalker() { return {nextNode() { index++; this.currentNode = nodes[index]; return index < nodes.length; }}; },
        },
        NodeFilter: {SHOW_TEXT: 4}, navigator: {language},
        localStorage: {
            getItem() { if (blockedStorage) throw new Error('blocked'); return saved; },
            setItem(_key, value) { if (blockedStorage) throw new Error('blocked'); saved = value; },
        },
        fetch(url, options) { return new Promise(resolve => requests.push({url, options, resolve})); },
        AbortController, URL, console: {error() {}},
        setTimeout() { return 1; }, clearTimeout() {}, setInterval() {}, alert() {}, confirm() { return false; },
    });
    vm.runInContext(script, context);
    return {context, element, nodes, requests, run: code => vm.runInContext(code, context)};
}

(async () => {
    const page = createPage('en-US', null);
    assert.equal(page.run('currentLanguage'), 'en');
    assert.equal(page.requests.length, 1);
    assert.match(page.element('refresh-button').innerHTML, /Refreshing/);
    assert(page.nodes.some(node => node.textContent.trim() === 'Add website'));
    page.element('siteName').value = 'Unsaved form';
    page.run("setLanguage('ru')");
    assert.equal(page.element('siteName').value, 'Unsaved form');
    assert.match(page.element('refresh-button').innerHTML, /Обновление/);
    assert.equal(page.requests.length, 1, 'language switching must not fetch data');
    assert.equal(page.run('fetchWebsites() === refreshPromise'), true);
    page.requests[0].resolve({ok: true, json: async () => []});
    await page.run('refreshPromise');
    assert.match(page.element('websites-tbody').innerHTML, /Нет мониторируемых/);
    page.run("setLanguage('en')");
    assert.match(page.element('websites-tbody').innerHTML, /No websites/);
    assert.match(page.element('refresh-status').textContent, /Data updated at/);
    assert.equal(page.element('refresh-button').disabled, false);

    page.run(`lastSites = [{id: 1, is_active: true, name: '<script>user</script>', url: 'https://example.com', last_status_code: 200,
        ssl_expires_at: '2028-01-01T00:00:00Z', stats: {uptime_percentage: 99.5, avg_response_ms: 123}}]; setLanguage('en');`);
    assert.match(page.element('websites-tbody').innerHTML, /99\.5%/);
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
    console.log('Dashboard RU/EN and monitoring tests passed');
})().catch(error => { console.error(error); process.exitCode = 1; });