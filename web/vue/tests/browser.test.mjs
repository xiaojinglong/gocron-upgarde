import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { readFile } from 'node:fs/promises'
import { after, before, test } from 'node:test'
import { chromium } from 'playwright-core'

const dist = new URL('../dist/', import.meta.url)
const date = '2025-03-24T01:02:03Z'
const host = {id: 7, alias: 'fixture-node', name: 'localhost', port: 5921, has_node_key: true}
const task = {id: 2, name: 'fixture-task', protocol: 2, level: 1, status: 1, hostname: 'fixture-node', command: 'fixture command', spec: '0 * * * * *', next_run_time: date, created: date, timeout: 0, retry_times: 0, retry_interval: 0, notify_status: 0, hosts: [{host_id: 7}]}
const user = {id: 3, name: 'fixture-user', email: 'test@example.test', status: 1, is_admin: 0}
const list = data => ({data, total: data.length})
const fixtureCaptchaImage = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR1sAAAAASUVORK5CYII='
const fixture = {
  '/api/task': {...list([task]), total: 22},
  '/api/task/2': task,
  '/api/host': list([host]),
  '/api/host/7': host,
  '/api/host/all': [host],
  '/api/task/log': list([{id: 4, task_id: 2, name: 'fixture-log', status: 2, protocol: 2, hostname: 'node-one<br>node-two', start_time: date, end_time: date, result: '<fixture result>'}]),
  '/api/user': list([user]),
  '/api/user/3': user,
  '/api/system/login-log': list([{id: 5, username: 'fixture-admin', ip: '127.0.0.1', created: date}]),
  '/api/system/dashboard': {
    timezone: 'Asia/Shanghai', tasks: {total: 8, enabled: 5, disabled: 3},
    yesterday: {date: '2025-03-23', distinct_tasks: 2, runs: 6, by_status: {success: 4, failure: 1, running: 0, canceled: 1, other: 0}},
    trend: Array.from({length: 7}, (_, i) => ({date: `2025-03-${18 + i}`, runs: i, by_status: {success: Math.max(0, i - 2), failure: Math.min(1, i)}})),
    recent_logins: [{id: 5, username: 'fixture-login', ip: '127.0.0.1', created: date}]
  },
  '/api/system/operation-log': {data: [{id: 4, actor: 'signed_api', actor_id: 0, action: 'disable', resource: 'task', resource_id: 2, created: date, outcome: 'success'}], next_before_id: 4},
  '/api/system/mail': {host: 'smtp.example.test', port: 25, user: 'fixture', has_password: true, template: '{{.Result}}', mail_users: []},
  '/api/system/slack': {url: 'https://example.test/slack', template: '{{.Result}}', channels: []},
  '/api/system/webhook': {url: 'https://example.test/webhook', template: '{{.Result}}'}
}
const errors = []
let browser, server, base

before(async () => {
  browser = await chromium.launch({ executablePath: process.env.GOCRON_BROWSER_PATH || undefined })
  server = createServer(async (req, res) => {
    const path = new URL(req.url, 'http://localhost').pathname
    try {
      if (path === '/' || /^\/public\/static\/[\w.-]+$/.test(path)) {
        const file = path === '/' ? 'index.html' : path.slice('/public/'.length)
        const type = {html: 'text/html', css: 'text/css', js: 'text/javascript'}[file.split('.').at(-1)]
        res.writeHead(200, { 'Content-Type': `${type}; charset=utf-8` })
        res.end(await readFile(new URL(file, dist)))
      } else {
        res.writeHead(404).end()
      }
    } catch (error) {
      errors.push(error)
      res.end()
    }
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  base = `http://127.0.0.1:${server.address().port}/`
})

after(async () => {
  await browser?.close()
  await new Promise(resolve => server ? server.close(resolve) : resolve())
  assert.deepEqual(errors, [])
})

async function open(t, {installed = true, admin = true} = {}) {
  const page = await browser.newPage({ timezoneId: 'UTC' })
  page.setDefaultTimeout(5000)
  t.after(() => page.close())
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => {
    if (message.type() === 'error' || /\[Vue warn\]|deprecated/i.test(message.text())) errors.push(message.text())
  })
  const requests = []
  let issued = 0
  await page.route('**/api/**', async route => {
    const request = route.request()
    const url = new URL(request.url())
    requests.push(request)
    let data = fixture[url.pathname]
    let code = 0
    if (url.pathname === '/api/install/status') {
      data = installed
    } else if (url.pathname === '/api/user/captcha') {
      data = {id: `fixture-challenge-${++issued}`, image: fixtureCaptchaImage}
    } else if (url.pathname === '/api/user/login') {
      const fields = new URLSearchParams(request.postData())
      const username = fields.get('username')
      data = {token: 'fixture-token', uid: username === 'fixture-other' ? 2 : 1, username, is_admin: admin ? 1 : 0}
      if (fields.get('captcha_id') !== `fixture-challenge-${issued}` || fields.get('captcha_code') !== '042731') {
        await route.fulfill({json: {code: 1, message: '验证码错误或已过期'}})
        return
      }
    } else if (url.pathname === '/api/system/operation-log' && url.searchParams.get('before_id') === '4') {
      data = {data: [{id: 1, actor: 'fixture-operator', actor_id: 1, action: 'save', resource: 'user', resource_id: 3, created: date, outcome: 'failure'}], next_before_id: 0}
    } else if (data === undefined && request.method() !== 'POST' && url.pathname !== '/api/task/run/2') {
      code = 404
      errors.push(`Unhandled request: ${request.method()} ${url.pathname}`)
    }
    await route.fulfill({json: {code, data, message: ''}})
  })
  return {page, requests}
}

async function login(page, path = '/task', username = 'fixture-admin', destination = path) {
  await page.goto(`${base}#${path}`)
  await page.getByPlaceholder('请输入用户名或邮箱').fill(` ${username} `)
  await page.getByPlaceholder('请输入密码').fill('test-pass')
  await page.getByRole('img', {name: '数字验证码图片'}).waitFor()
  await page.getByPlaceholder('请输入验证码').fill('042731')
  const request = page.waitForRequest('**/api/user/login')
  await page.getByRole('button', {name: '登录', exact: true}).click()
  const loginRequest = await request
  assert.equal(loginRequest.headers()['content-type'], 'application/x-www-form-urlencoded')
  const fields = Object.fromEntries(new URLSearchParams(loginRequest.postData()))
  assert.match(fields.captcha_id, /^fixture-challenge-\d+$/)
  assert.deepEqual({...fields, captcha_id: undefined}, {username, password: 'test-pass', captcha_id: undefined, captcha_code: '042731'})
  await page.waitForURL(`${base}#${destination}`)
}

for (const [resource, id] of [['task', task.id], ['user', user.id]]) {
  test(`${resource} status changes only when the server confirms it`, async t => {
    const {page} = await open(t)
    const mutationURL = `**/api/${resource}/disable/${id}`
    let finishRequest
    const pending = new Promise(resolve => { finishRequest = resolve })
    let received = 0
    await page.route(mutationURL, async route => {
      assert.equal(route.request().method(), 'POST')
      if (++received === 1) {
        await pending
        await route.fulfill({json: {code: 1, message: '状态修改未确认'}})
      } else {
        await route.fulfill({json: {code: 0, data: null}})
      }
    })
    t.after(() => finishRequest?.())
    await login(page, `/${resource}`)
    const toggle = page.getByRole('switch')
    const control = page.locator('.el-switch__core')
    await control.waitFor()
    assert.equal(await toggle.getAttribute('aria-checked'), 'true')

    const first = page.waitForRequest(mutationURL)
    await control.click()
    await first
    assert.equal(await toggle.getAttribute('aria-checked'), 'true')
    assert.ok(await toggle.isDisabled())
    finishRequest()
    await page.getByText('状态修改未确认', {exact: true}).waitFor()
    await page.getByRole('switch', {checked: true}).and(page.locator(':enabled')).waitFor({state: 'attached'})

    const second = page.waitForResponse(mutationURL)
    await control.click()
    await second
    await page.getByRole('switch', {checked: false}).waitFor({state: 'attached'})
    assert.equal(received, 2)
  })
}

for (const pending of [false, true]) {
  test(`first issuance or pending rotation uses download (pending=${pending})`, async t => {
    const {page} = await open(t)
    await page.route(url => url.pathname === '/api/host', route => route.fulfill({json: {code: 0, data: list([{...host, has_node_key: pending, has_pending_node_key_rotation: pending}])}}))
    await login(page, '/host')
    await page.getByRole('button', {name: '重新生成节点程序', exact: true}).click()
    await page.getByText(pending ? /待轮换密钥立即失效/ : /这是首次签发/).waitFor()
    assert.equal(await page.getByRole('radio', {name: /60 分钟/}).count(), 0)
    const request = page.waitForRequest('**/api/host/regenerate-program/7')
    await page.getByRole('button', {name: '确认生成并下载', exact: true}).click()
    assert.equal((await request).postData(), 'platform=linux-amd64&grace_minutes=0')
  })
}

test('regenerating a node program replaces online rotation and downloads an executable', async t => {
  const {page, requests} = await open(t)
  const url = '**/api/host/regenerate-program/7'
  const filename = 'gocron-node-7-linux-arm64'
  const binary = Buffer.from('7f454c46', 'hex')
  let regenerations = 0
  await page.route(url, route => {
    regenerations++
    return route.fulfill({contentType: 'application/octet-stream', headers: {
      'content-disposition': `attachment; filename="${filename}"`
    }, body: binary})
  })
  await login(page, '/host')
  const row = page.getByRole('row').filter({hasText: 'fixture-node'})
  assert.equal(await row.getByRole('button', {name: '在线轮换密钥', exact: true}).count(), 0)
  await row.getByRole('button', {name: '重新生成节点程序', exact: true}).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByText('重新生成节点程序', {exact: true}).waitFor()
  await dialog.locator('.el-select').click()
  await page.getByRole('option', {name: 'Linux ARM64'}).click()
  await dialog.getByText('立即失效', {exact: true}).click()
  const request = page.waitForRequest(req => new URL(req.url()).pathname === '/api/host/regenerate-program/7')
  const download = page.waitForEvent('download')
  await dialog.getByRole('button', {name: '确认生成并下载', exact: true}).evaluate(button => { button.click(); button.click() })
  const sent = await request
  assert.equal(sent.method(), 'POST')
  assert.equal(sent.headers()['auth-token'], 'fixture-token')
  assert.equal(sent.postData(), 'platform=linux-arm64&grace_minutes=0')
  const downloaded = await download
  assert.equal(downloaded.suggestedFilename(), filename)
  assert.deepEqual(await readFile(await downloaded.path()), binary)
  await page.getByText(/请使用下载的新程序替换旧节点并重新启动/).waitFor()
  assert.equal(regenerations, 1)
  assert.equal(await page.getByRole('dialog', {name: '重新生成节点程序'}).count(), 0)
  assert.equal(requests.some(req => req.url().includes('/rotate-key/')), false)
})

test('saved node programs can be downloaded again from the node history', async t => {
  const {page} = await open(t)
  const binary = Buffer.from('7f454c46', 'hex')
  const programs = [
    {id: 51, host_id: 7, generation: 1, format: 'standalone', platform: 'linux-amd64',
      filename: 'gocron-node-7-linux-amd64', size: binary.length, sha256: 'a'.repeat(64), created: date, current: true},
    {id: 50, host_id: 7, generation: 0, format: 'zip', platform: 'linux-arm64',
      filename: 'gocron-node-7-linux-arm64.zip', size: 4096, sha256: 'b'.repeat(64), created: date, current: false}
  ]
  await page.route(url => url.pathname === '/api/host/programs/7', route => route.fulfill({json: {code: 0, data: programs}}))
  await page.route('**/api/host/program/51', route => route.fulfill({
    contentType: 'application/octet-stream',
    headers: {'content-disposition': 'attachment; filename="gocron-node-7-linux-amd64"'},
    body: binary
  }))
  await login(page, '/host')
  await page.getByRole('row').filter({hasText: 'fixture-node'}).getByRole('button', {name: '程序记录', exact: true}).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByText('单文件程序', {exact: true}).waitFor()
  await dialog.getByText('ZIP 安装包', {exact: true}).waitFor()
  await dialog.getByText('当前', {exact: true}).waitFor()
  await dialog.getByText('历史', {exact: true}).waitFor()
  const request = page.waitForRequest('**/api/host/program/51')
  const download = page.waitForEvent('download')
  await dialog.getByRole('row').filter({hasText: '单文件程序'}).getByRole('button', {name: '再次下载', exact: true}).click()
  const sent = await request
  assert.equal(sent.method(), 'GET')
  assert.equal(sent.headers()['auth-token'], 'fixture-token')
  const downloaded = await download
  assert.equal(downloaded.suggestedFilename(), 'gocron-node-7-linux-amd64')
  assert.deepEqual(await readFile(await downloaded.path()), binary)
  await page.getByText('已下载保存的节点程序', {exact: true}).waitFor()
})

test('operation audit labels node program actions in Chinese', async t => {
  const {page} = await open(t)
  const original = fixture['/api/system/operation-log']
  fixture['/api/system/operation-log'] = {data: [
    {id: 3, actor: 'admin', actor_id: 1, action: 'create_standalone', resource: 'host', resource_id: 7, created: date, outcome: 'success'},
    {id: 2, actor: 'admin', actor_id: 1, action: 'regenerate_program', resource: 'host', resource_id: 7, created: date, outcome: 'success'},
    {id: 1, actor: 'admin', actor_id: 1, action: 'download_program', resource: 'host', resource_id: 7, created: date, outcome: 'success'}
  ], next_before_id: 0}
  t.after(() => { fixture['/api/system/operation-log'] = original })
  await login(page, '/dashboard')
  await page.getByText('生成节点程序', {exact: true}).waitFor()
  await page.getByText('重新生成节点程序', {exact: true}).waitFor()
  await page.getByText('再次下载节点程序', {exact: true}).waitFor()
})

async function fillNewNode(page) {
  await login(page, '/host')
  await page.getByRole('button', {name: '新增', exact: true}).click()
  await page.getByRole('heading', {name: '新增节点'}).waitFor()
  await page.getByRole('textbox', {name: '节点名称'}).fill('bundle-node')
  await page.getByRole('textbox', {name: '主机名'}).fill('node.example.test')
}

for (const [mode, architecture, endpoint, mime, extension, supplied] of [
  ['单文件可执行程序', 'AMD64', 'create-standalone', 'application/octet-stream', '', 'gocron-node-8-linux-amd64'],
  ['单文件可执行程序', 'ARM64', 'create-standalone', 'application/octet-stream', '', '../unexpected-name'],
  ['ZIP 安装包（兼容）', 'ARM64', 'create-bundle', 'application/zip', '.zip', 'gocron-node-8-linux-arm64.zip']
]) {
test(`new node downloads ${mode} ${architecture} through authenticated POST`, async t => {
  const {page, requests} = await open(t)
  const platform = `linux-${architecture.toLowerCase()}`
  const filename = supplied.startsWith('../') ? `gocron-node-${platform}${extension}` : supplied
  const binary = Buffer.from(extension ? '504b0506' : '7f454c46', 'hex')
  await page.addInitScript(() => {
    window.revokedBundleURLs = []
    const revoke = URL.revokeObjectURL
    URL.revokeObjectURL = url => {
      window.revokedBundleURLs.push(url)
      revoke.call(URL, url)
    }
  })
  const url = `**/api/host/${endpoint}`
  await page.route(url, async route => {
    await route.fulfill({contentType: mime, headers: {
      'content-disposition': `attachment; filename="${supplied}"`
    }, body: binary})
  })
  await fillNewNode(page)
  if (extension) {
    await page.getByRole('combobox', {name: '安装方式'}).press('Enter')
    await page.getByRole('option', {name: mode, exact: true}).click()
  }
  if (architecture === 'ARM64') {
    await page.getByRole('combobox', {name: 'Linux 平台'}).press('Enter')
    await page.getByRole('option', {name: 'Linux ARM64', exact: true}).click()
  }
  const request = page.waitForRequest(url)
  const download = page.waitForEvent('download')
  await page.getByRole('button', {name: extension ? '保存并下载 ZIP 安装包' : '保存并下载可执行文件', exact: true}).click()
  const sent = await request
  assert.equal(sent.method(), 'POST')
  assert.equal(sent.headers()['auth-token'], 'fixture-token')
  assert.equal(sent.headers()['content-type'], 'application/x-www-form-urlencoded')
  assert.equal(new URL(sent.url()).search, '')
  assert.deepEqual(Object.fromEntries(new URLSearchParams(sent.postData())), {
    alias: 'bundle-node', name: 'node.example.test', port: '5921', remark: '', platform
  })
  const downloaded = await download
  assert.equal(downloaded.suggestedFilename(), filename)
  assert.deepEqual(await readFile(await downloaded.path()), binary)
  await page.waitForURL(`${base}#/host`)
  await page.waitForFunction(() => window.revokedBundleURLs.some(url => url.startsWith('blob:')))
  assert.equal(requests.some(req => req.url().endsWith('/api/host/store')), false)
  assert.equal(await page.getByRole('dialog').count(), 0)
})
}

test('standalone business error keeps the form and permits explicit manual provisioning', async t => {
  const {page, requests} = await open(t)
  const manualKey = 'fixture-one-time-node-secret'
  let downloads = 0
  page.on('download', () => { downloads++ })
  await page.route('**/api/host/create-standalone', async route => {
    // Auth and other middleware can also wrap errors in JSON on a 2xx status.
    await route.fulfill({json: {code: 1, message: '当前平台的安装包不可用'}})
  })
  await page.route('**/api/host/store', async route => {
    await route.fulfill({json: {code: 0, data: {id: 8, node_key: manualKey}}})
  })
  await fillNewNode(page)
  const bundle = page.waitForRequest('**/api/host/create-standalone')
  await page.getByRole('button', {name: '保存并下载可执行文件', exact: true}).click()
  assert.equal(new URLSearchParams((await bundle).postData()).get('platform'), 'linux-amd64')
  await page.getByRole('alert').getByText('当前平台的安装包不可用', {exact: true}).waitFor()
  assert.equal(await page.getByRole('textbox', {name: '节点名称'}).inputValue(), 'bundle-node')
  assert.equal(requests.some(req => req.url().endsWith('/api/host/store')), false)
  assert.equal(downloads, 0)
  await page.getByRole('combobox', {name: '安装方式'}).press('Enter')
  await page.getByRole('option', {name: '手动配置（仅显示密钥）', exact: true}).click()
  assert.equal(await page.getByRole('combobox', {name: 'Linux 平台'}).count(), 0)
  const manual = page.waitForRequest('**/api/host/store')
  await page.getByRole('button', {name: '保存', exact: true}).click()
  assert.equal(new URLSearchParams((await manual).postData()).has('platform'), false)
  const dialog = page.getByRole('dialog', {name: '节点密钥（仅显示一次）'})
  assert.equal(await dialog.getByRole('textbox', {name: '节点密钥'}).inputValue(), manualKey)
  assert.equal((await page.evaluate(() => JSON.stringify([localStorage, sessionStorage, location.href]))).includes(manualKey), false)
  await dialog.getByRole('button', {name: '关闭并清除显示'}).click()
  await page.waitForURL(`${base}#/host`)
  assert.equal(await page.getByRole('textbox', {name: '节点密钥'}).count(), 0)
})

const standalone = {...host, id: 8, alias: 'standalone-node', standalone_platform: 'linux-arm64'}
const serverUnix = 1700000000 // Intentionally far from the browser's clock.
function mockGrace(page, state) {
  return page.route(url => url.pathname === '/api/host', route => route.fulfill({json: {code: 0, data: {
    ...list([host, {...standalone, ...state}]), server_unix: serverUnix
  }}}))
}

test('standalone replacement requires confirmation and uses the stored Linux platform', async t => {
  const {page, requests} = await open(t)
  const state = {}
  await mockGrace(page, state)
  const url = '**/api/host/replace-standalone/8'
  const filename = 'gocron-node-8-linux-arm64'
  const binary = Buffer.from('7f454c46', 'hex')
  let replacements = 0
  await page.route(url, route => {
    replacements++
    Object.assign(state, {grace_until: serverUnix + 3600, grace_generation: 9})
    return route.fulfill({contentType: 'application/octet-stream', headers: {
      'content-disposition': `attachment; filename="${filename}"`
    }, body: binary})
  })
  await login(page, '/host')
  const row = page.getByRole('row').filter({hasText: 'standalone-node'})
  await row.getByText('Linux ARM64', {exact: true}).waitFor()
  assert.equal(await row.getByRole('button', {name: '在线轮换密钥', exact: true}).count(), 0)
  const replace = row.getByRole('button', {name: '重新生成节点程序', exact: true})
  await replace.click()
  const grace = page.getByRole('radio', {name: /60 分钟/})
  assert.ok(await grace.isChecked())
  await page.getByText('立即失效', {exact: true}).click()
  await page.getByText(/生成成功后，旧节点身份立即失效/).waitFor()
  assert.equal(await page.getByRole('combobox', {name: 'Linux 平台'}).count(), 0)
  await page.getByRole('dialog').getByRole('button', {name: '取消', exact: true}).click()
  assert.equal(requests.some(req => req.url().includes('/replace-standalone/')), false)
  await replace.click()
  assert.ok(await grace.isChecked())
  const request = page.waitForRequest(url)
  const download = page.waitForEvent('download')
  await page.getByRole('button', {name: '确认替换并下载', exact: true}).evaluate(button => { button.click(); button.click() })
  const sent = await request
  assert.equal(sent.method(), 'POST')
  assert.equal(sent.headers()['auth-token'], 'fixture-token')
  assert.equal(sent.postData(), 'grace_minutes=60')
  const downloaded = await download
  assert.equal(downloaded.suggestedFilename(), filename)
  assert.deepEqual(await readFile(await downloaded.path()), binary)
  await page.getByText(/请使用下载的可执行文件替换/).waitFor()
  await row.getByText(/宽限剩余 (60:00|59:59)/).waitFor()
  assert.equal(replacements, 1)
  assert.equal(await page.getByRole('textbox', {name: '节点密钥'}).count(), 0)
})

test('standalone immediate replacement explicitly opts out of grace', async t => {
  const {page} = await open(t)
  await mockGrace(page, {})
  const url = '**/api/host/replace-standalone/8'
  await page.route(url, route => route.fulfill({json: {code: 1, message: '节点状态已更新'}}))
  await login(page, '/host')
  await page.getByRole('row').filter({hasText: 'standalone-node'}).getByRole('button', {name: '重新生成节点程序', exact: true}).click()
  await page.getByText('立即失效', {exact: true}).click()
  const request = page.waitForRequest(url)
  await page.getByRole('button', {name: '确认替换并下载'}).click()
  assert.equal((await request).postData(), 'grace_minutes=0')
  await page.getByText('节点状态已更新').waitFor()
})

test('standalone grace only permits immediate reissue and ends with the confirmed generation', async t => {
  const {page} = await open(t)
  const state = {grace_until: serverUnix + 120, grace_generation: 42}
  await mockGrace(page, state)
  const replaceURL = '**/api/host/replace-standalone/8'
  await page.route(replaceURL, route => route.fulfill({json: {code: 1, message: '生成失败'}}))
  const endURL = '**/api/host/end-grace/8'
  let ends = 0
  await page.route(endURL, route => {
    ends++
    state.grace_until = 0
    return route.fulfill({json: {code: 0}})
  })
  await login(page, '/host')
  await page.setViewportSize({width: 375, height: 720})
  await page.getByText('宽限剩余 01:59').waitFor()
  await page.getByRole('row').filter({hasText: 'standalone-node'}).getByRole('button', {name: '重新生成节点程序', exact: true}).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByText(/下载丢失.*当前和上一版.*立即失效/).waitFor()
  assert.equal(await dialog.getByRole('radio').count(), 0)
  const bounds = await dialog.boundingBox()
  assert.ok(bounds.x >= 0 && bounds.x + bounds.width <= 375)
  const replacement = page.waitForRequest(replaceURL)
  await dialog.getByRole('button', {name: '确认立即补发'}).click()
  assert.equal((await replacement).postData(), 'grace_minutes=0')
  await page.getByText('生成失败').waitFor()
  const end = page.getByRole('button', {name: '提前结束', exact: true})
  await end.click()
  await dialog.getByRole('button', {name: '取消'}).click()
  assert.equal(ends, 0)
  await end.click()
  const request = page.waitForRequest(endURL)
  await dialog.getByRole('button', {name: '确认提前结束'}).evaluate(button => { button.click(); button.click() })
  const sent = await request
  assert.equal(sent.method(), 'POST')
  assert.equal(sent.postData(), 'generation=42')
  await end.waitFor({state: 'detached'})
  assert.equal(ends, 1)
})

test('standalone grace expires locally without a mutation and is admin-only', async t => {
  for (const admin of [false, true]) {
    const {page, requests} = await open(t, {admin})
    await mockGrace(page, {grace_until: serverUnix + 2, grace_generation: 8})
    await login(page, '/host')
    await page.getByText('standalone-node').waitFor()
    const end = page.getByRole('button', {name: '提前结束', exact: true})
    if (admin) {
      await end.waitFor()
      await end.waitFor({state: 'detached'})
      assert.equal(requests.some(r => r.url().includes('/end-grace/')), false)
    } else {
      assert.equal(await page.getByText(/宽限剩余|提前结束|重新生成节点程序/).count(), 0)
    }
  }
})

test('unexpected standalone download content is not saved or auto-fallback provisioned', async t => {
  const {page, requests} = await open(t)
  let downloadCount = 0
  page.on('download', () => { downloadCount++ })
  await page.route('**/api/host/create-standalone', route => route.fulfill({
    status: 200, contentType: 'text/html', body: '<html>proxy response</html>'
  }))
  await fillNewNode(page)
  await page.getByRole('button', {name: '保存并下载可执行文件', exact: true}).click()
  await page.getByRole('alert').getByText(/请先检查节点列表中是否已创建/).waitFor()
  assert.equal(downloadCount, 0)
  assert.equal(requests.some(req => /\/api\/host\/(store|create-bundle)$/.test(req.url())), false)
})

test('standalone node edits keep the embedded hostname and port fixed', async t => {
  const {page} = await open(t)
  await page.route('**/api/host/7', route => route.fulfill({json: {code: 0, data: {...host, standalone_platform: 'linux-amd64'}}}))
  await login(page, '/host/edit/7')
  const hostname = page.getByRole('textbox', {name: '主机名'})
  const port = page.getByRole('textbox', {name: '端口'})
  await page.getByText(/主机名和端口已写入可执行文件/).waitFor()
  assert.equal(await hostname.isDisabled(), true)
  assert.equal(await port.isDisabled(), true)
  await page.getByRole('textbox', {name: '节点名称'}).fill('renamed-node')
  const saved = page.waitForRequest('**/api/host/store')
  await page.getByRole('button', {name: '保存', exact: true}).click()
  const fields = new URLSearchParams((await saved).postData())
  assert.equal(fields.get('name'), 'localhost')
  assert.equal(fields.get('port'), '5921')
  assert.equal(fields.get('alias'), 'renamed-node')
})

test('login refreshes the image after a rejected verification code', async t => {
  const {page} = await open(t)
  await page.goto(`${base}#/user/login`)
  await page.getByRole('img', {name: '数字验证码图片'}).waitFor()
  await page.getByPlaceholder('请输入用户名或邮箱').fill('fixture-admin')
  await page.getByPlaceholder('请输入密码').fill('test-pass')
  const input = page.getByPlaceholder('请输入验证码')
  await input.fill('111111')
  const refreshed = page.waitForResponse('**/api/user/captcha')
  await page.getByRole('button', {name: '登录', exact: true}).click()
  await refreshed
  await page.getByText('验证码错误或已过期', {exact: true}).waitFor()
  await page.getByRole('img', {name: '数字验证码图片'}).waitFor()
  assert.equal(await input.inputValue(), '')
  await input.fill('042731')
  const login = page.waitForRequest('**/api/user/login')
  await page.getByRole('button', {name: '登录', exact: true}).click()
  assert.equal(new URLSearchParams((await login).postData()).get('captcha_id'), 'fixture-challenge-2')
  await page.waitForURL(/#\/dashboard$/)
})

test('admin lands on the dashboard from root before and after signing in', async t => {
  const {page, requests} = await open(t)
  await login(page, '/', 'fixture-admin', '/dashboard')
  await page.getByRole('heading', {name: '运行概览'}).waitFor()
  assert.equal(requests.some(req => new URL(req.url()).pathname === '/api/task'), false)
  await page.getByRole('menuitem', {name: '任务管理', exact: true}).click()
  await page.waitForURL(`${base}#/task`)
  await page.getByRole('link', {name: /GoCron 管理控制台/}).click()
  await page.waitForURL(`${base}#/dashboard`)
})

test('uninstalled server redirects to setup and switches database forms', async t => {
  const {page} = await open(t, {installed: false})
  await page.goto(base)
  await page.waitForURL(`${base}#/install`)
  await page.getByRole('button', {name: '安装', exact: true}).waitFor()
  await page.locator('#main-container').getByText('MySQL', {exact: true}).click()
  await page.getByRole('option', {name: /postgres/i}).click()
  await page.locator('.el-form-item').filter({hasText: '端口'}).locator('input').waitFor()
  assert.equal(await page.locator('.el-form-item').filter({hasText: '端口'}).locator('input').inputValue(), '5432')
})

test('install keeps database guidance visible and preserves form fields for retry', async t => {
  const {page} = await open(t, {installed: false})
  await page.goto(base)
  await page.waitForURL(`${base}#/install`)
  const messages = ['数据库「demo」不存在。请先创建该数据库。', '数据库「demo」中已有同名表：gc_task。请更换表前缀。']
  let attempt = 0
  await page.route('**/api/install/store', r => r.fulfill({json: {code: 1, message: messages[attempt++]}}))
  const field = label => page.locator('.el-form-item').filter({has: page.getByText(label, {exact: true})}).locator('input')
  await field('用户名').fill('dbuser')
  await field('密码').first().fill('fixture-password')
  await field('数据库名称').fill('demo')
  await field('表前缀').fill('gc_')
  await field('账号').fill('admin')
  await field('邮箱').fill('admin@example.com')
  await field('密码').last().fill('fixture-admin')
  await field('确认密码').fill('fixture-admin')
  for (const message of messages) {
    await page.getByRole('button', {name: '安装', exact: true}).click()
    await page.locator('.el-alert').getByText(message, {exact: true}).waitFor()
    assert.equal(await field('数据库名称').inputValue(), 'demo')
    assert.equal(await field('表前缀').inputValue(), 'gc_')
  }
})

test('admin task list retains filters, pagination, expand, confirmation and results', async t => {
  const {page, requests} = await open(t)
  await login(page, '/task?host_id=7')
  await page.getByText('fixture-task', {exact: true}).waitFor()
  assert.equal(requests.find(req => new URL(req.url()).pathname === '/api/task').headers()['auth-token'], 'fixture-token')
  assert.equal(new URL(requests.find(req => new URL(req.url()).pathname === '/api/task').url()).searchParams.get('host_id'), '7')
  await page.getByText('2025-03-24 01:02:03', {exact: true}).waitFor()
  await page.locator('.el-table__expand-icon').first().click()
  await page.getByText('fixture command', {exact: true}).waitFor()
  const pageTwo = page.waitForRequest(req => new URL(req.url()).searchParams.get('page') === '2')
  await page.getByRole('button', {name: '下一页'}).click()
  await pageTwo
  await page.getByRole('button', {name: '手动执行'}).click()
  await page.getByRole('button', {name: '取消'}).click()
  assert.equal(requests.some(req => req.url().endsWith('/api/task/run/2')), false)
  await page.getByRole('button', {name: '手动执行'}).click()
  const run = page.waitForRequest('**/api/task/run/2')
  await page.getByRole('button', {name: '确定'}).click()
  await run
  await page.getByRole('button', {name: '查看日志'}).click()
  await page.waitForURL(`${base}#/task/log?task_id=2`)
  await page.getByText('node-one', {exact: true}).waitFor()
  await page.getByRole('button', {name: '查看结果'}).click()
  await page.getByRole('dialog', {name: '任务执行结果'}).getByText('<fixture result>').waitFor()
})

test('admin navigation opens settings, user and host forms and logs out', async t => {
  const {page} = await open(t)
  await login(page)
  await page.getByRole('menuitem', {name: '系统管理'}).click()
  await page.waitForURL(`${base}#/system/notification/email`)
  await page.getByRole('tab', {name: 'Slack'}).click()
  await page.waitForURL(`${base}#/system/notification/slack`)
  await page.getByRole('button', {name: '新增Channel'}).click()
  await page.getByRole('dialog').waitFor()
  const channel = page.getByRole('dialog').locator('input')
  await channel.fill('fixture-channel')
  const add = page.waitForRequest('**/api/system/slack/channel')
  await page.getByRole('dialog').getByRole('button', {name: '确 定'}).click()
  assert.equal((await add).postData(), 'channel=fixture-channel')
  await page.getByRole('tab', {name: 'Webhook'}).click()
  await page.waitForURL(`${base}#/system/notification/webhook`)
  await page.getByRole('tab', {name: '登录日志'}).click()
  await page.getByText('2025-03-24 01:02:03', {exact: true}).waitFor()
  await page.getByRole('menuitem', {name: '用户管理'}).click()
  await page.getByText('fixture-user', {exact: true}).waitFor()
  await page.getByRole('button', {name: '编辑', exact: true}).click()
  await page.getByText('管理员', {exact: true}).click()
  assert.equal(await page.getByRole('radio', {name: '管理员'}).isChecked(), true)
  const store = page.waitForRequest('**/api/user/store')
  await page.getByRole('button', {name: '保存'}).click()
  assert.equal(new URLSearchParams((await store).postData()).get('is_admin'), '1')
  await page.getByRole('menuitem', {name: '任务节点'}).click()
  await page.getByText('fixture-node', {exact: true}).waitFor()
  await page.getByRole('button', {name: '编辑', exact: true}).click()
  const port = page.locator('.el-form-item').filter({hasText: '端口'}).locator('input')
  await port.fill('5922')
  const hostStore = page.waitForRequest('**/api/host/store')
  await page.getByRole('button', {name: '保存'}).click()
  assert.equal(new URLSearchParams((await hostStore).postData()).get('port'), '5922')
  await page.getByRole('menuitem', {name: /fixture-admin/}).hover()
  await page.getByRole('menuitem', {name: '退出'}).click()
  await page.getByRole('heading', {name: '用户登录'}).waitFor()
  assert.equal(await page.evaluate(() => localStorage.getItem('token')), null)
})

test('task command shows Unicode count and blocks a 2001-character edit', async t => {
  const {page, requests} = await open(t)
  await login(page, '/task/edit/2')
  const input = page.getByPlaceholder('请输入shell命令')
  await input.waitFor()
  const limit = '中🚀'.repeat(1000)
  await input.fill(limit + 'a')
  await page.getByText('2001 / 2000 字符').waitFor()
  await page.getByRole('button', {name: '保存', exact: true}).click()
  await page.getByText('命令长度不能超过 2000 个字符').waitFor()
  assert.equal(requests.some(req => req.url().endsWith('/task/store')), false)
  await input.fill(limit)
  await page.getByText('2000 / 2000 字符').waitFor()
  const save = page.waitForRequest('**/api/task/store')
  await page.getByRole('button', {name: '保存', exact: true}).click()
  assert.equal(new URLSearchParams((await save).postData()).get('command'), limit)
})

test('task edit preserves selected hosts and numeric form values', async t => {
  const {page} = await open(t)
  await login(page, '/task/edit/2')
  assert.equal(await page.getByRole('complementary', {name: '任务管理菜单'}).count(), 0)
  const command = page.getByPlaceholder('请输入shell命令')
  await page.locator('textarea').filter({visible: true}).first().waitFor()
  await page.getByText('fixture-node - localhost', {exact: true}).filter({visible: true}).waitFor()
  await command.fill('updated fixture command')
  const save = page.waitForRequest('**/api/task/store')
  await page.getByRole('button', {name: '保存'}).click()
  const params = new URLSearchParams((await save).postData())
  assert.equal(params.get('host_id'), '7')
  assert.equal(params.get('timeout'), '0')
  assert.equal(params.get('command'), 'updated fixture command')
  await page.waitForURL(`${base}#/task`)
})

test('nonadmin can view tasks but admin route resolves to not found', async t => {
  const {page, requests} = await open(t, {admin: false})
  await login(page, '/', 'fixture-user', '/task')
  await page.getByText('fixture-task', {exact: true}).waitFor()
  assert.equal(await page.getByRole('button', {name: '手动执行'}).count(), 0)
  await page.getByRole('button', {name: '任务日志', exact: true}).click()
  await page.waitForURL(`${base}#/task/log`)
  await page.getByRole('link', {name: /GoCron 管理控制台/}).click()
  await page.waitForURL(`${base}#/task`)
  assert.equal(await page.getByRole('menuitem', {name: '仪表盘'}).count(), 0)
  for (const path of ['/dashboard', '/system/login-log']) {
    await page.goto(`${base}#${path}`)
    await page.waitForURL(`${base}#/404.html`)
    await page.getByRole('dialog').waitFor()
  }
  assert.equal(requests.some(req => /\/api\/system\/(?:dashboard|login-log)$/.test(new URL(req.url()).pathname)), false)
  await page.goto(`${base}#/user`)
  await page.waitForURL(`${base}#/404.html`)
  await page.getByRole('dialog').waitFor()
})

test('applied filters restore across reload and navigation, with explicit same-page query overrides', async t => {
  const {page} = await open(t)
  const requestFor = path => page.waitForRequest(req => new URL(req.url()).pathname === path).then(req => new URL(req.url()).searchParams)
  await login(page)
  const taskName = page.locator('.el-form-item').filter({hasText: '任务名称'}).locator('input')
  await taskName.fill('saved task')
  let request = requestFor('/api/task')
  await page.getByRole('button', {name: '搜索'}).click()
  assert.equal((await request).get('name'), 'saved task')
  request = requestFor('/api/task')
  await page.reload()
  assert.equal((await request).get('name'), 'saved task')
  request = requestFor('/api/task')
  await page.goto(`${base}#/task?host_id=7&name=`)
  const override = await request
  assert.equal(override.get('host_id'), '7')
  assert.equal(override.get('name'), '')
  request = requestFor('/api/task')
  await page.goto(`${base}#/task`)
  assert.equal((await request).get('name'), 'saved task')
  request = requestFor('/api/task')
  await page.getByRole('button', {name: '重置'}).click()
  assert.equal((await request).get('name'), '')
  request = requestFor('/api/task')
  await page.reload()
  assert.equal((await request).get('name'), '')
})

test('list filters survive logout without crossing accounts or pages', async t => {
  const {page} = await open(t)
  const requestFor = path => page.waitForRequest(req => new URL(req.url()).pathname === path).then(req => new URL(req.url()).searchParams)
  await login(page, '/host')
  await page.locator('.el-form-item').filter({hasText: '主机名'}).locator('input').fill('saved node')
  let request = requestFor('/api/host')
  await page.getByRole('button', {name: '搜索'}).click()
  assert.equal((await request).get('name'), 'saved node')
  request = requestFor('/api/task')
  await page.getByRole('menuitem', {name: '任务管理'}).click()
  assert.equal((await request).get('name'), '')
  await page.getByRole('menuitem', {name: /fixture-admin/}).hover()
  await page.getByRole('menuitem', {name: '退出'}).click()
  await page.getByRole('heading', {name: '用户登录'}).waitFor()
  request = requestFor('/api/host')
  await login(page, '/host', 'fixture-other')
  assert.equal((await request).get('name'), '')
  await page.getByRole('menuitem', {name: /fixture-other/}).hover()
  await page.getByRole('menuitem', {name: '退出'}).click()
  await page.getByRole('heading', {name: '用户登录'}).waitFor()
  request = requestFor('/api/host')
  await login(page, '/host')
  assert.equal((await request).get('name'), 'saved node')
  const stored = await page.evaluate(() => Object.entries(localStorage).filter(([key]) => key.startsWith('gocron:list-search:')))
  assert.equal(stored.length, 1)
  assert.deepEqual(JSON.parse(stored[0][1]), {page_size: 20, id: '', name: 'saved node'})
})

test('page size is restored independently of page number', async t => {
  const {page} = await open(t)
  await login(page)
  await page.getByText('fixture-task', {exact: true}).waitFor()
  await page.locator('.el-pagination__sizes').click()
  const sizeChange = page.waitForRequest(req => new URL(req.url()).pathname === '/api/task')
  await page.getByRole('option', {name: '10条/页'}).click()
  assert.equal(new URL((await sizeChange).url()).searchParams.get('page_size'), '10')
  const nextPage = page.waitForRequest(req => new URL(req.url()).pathname === '/api/task' && new URL(req.url()).searchParams.get('page') === '2')
  await page.getByRole('button', {name: '下一页'}).click()
  await nextPage
  const reloadRequest = page.waitForRequest(req => new URL(req.url()).pathname === '/api/task')
  await page.reload()
  const params = new URL((await reloadRequest).url()).searchParams
  assert.equal(params.get('page_size'), '10')
  assert.equal(params.get('page'), '1')
})

test('desktop login panels fill the viewport without an outer card', async t => {
  const {page} = await open(t)
  await page.setViewportSize({width: 1440, height: 900})
  await page.goto(`${base}#/user/login`)
  await page.getByRole('img', {name: '数字验证码图片'}).waitFor()
  assert.deepEqual(await page.locator('.entry-frame').boundingBox(), {x: 0, y: 0, width: 1440, height: 900})
  assert.deepEqual(await page.locator('.signal-panel').boundingBox(), {x: 0, y: 0, width: 720, height: 900})
})

test('authenticated console uses full width with internal gutters on wide screens', async t => {
  const {page} = await open(t)
  await page.setViewportSize({width: 2200, height: 900})
  await login(page, '/dashboard')
  for (const path of ['/dashboard', '/task', '/task/log', '/host', '/user', '/system/notification/email', '/system/login-log']) {
    await page.goto(`${base}#${path}`)
    await page.waitForURL(`${base}#${path}`)
    const {x, width, padding} = await page.locator('#main-container').evaluate(main => {
      const {x, width} = main.getBoundingClientRect()
      return {x, width, padding: parseFloat(getComputedStyle(main).paddingLeft)}
    })
    assert.equal(x, 0, path)
    assert.equal(width, 2200, path)
    assert.ok(padding > 0 && padding <= 48, path)
  }
})

test('task list links to logs immediately after refresh and logs can return to the list', async t => {
  const {page} = await open(t)
  await login(page, '/task')
  const main = page.locator('#main-container')
  assert.equal(await main.getByRole('complementary', {name: '任务管理菜单'}).count(), 0)
  const refresh = main.getByRole('button', {name: '刷新', exact: true})
  const logs = main.getByRole('button', {name: '任务日志', exact: true})
  assert.ok((await refresh.boundingBox()).x < (await logs.boundingBox()).x)
  await logs.click()
  await page.waitForURL(`${base}#/task/log`)
  await page.getByRole('heading', {name: '任务日志'}).waitFor()
  assert.equal(await main.getByRole('complementary', {name: '任务管理菜单'}).count(), 0)
  await main.getByRole('button', {name: '返回任务列表'}).click()
  await page.waitForURL(`${base}#/task`)
})

test('system tabs share one horizontal order on every settings and login log route', async t => {
  const {page} = await open(t)
  await login(page, '/system/login-log')
  const main = page.locator('#main-container')
  const labels = ['邮件', 'Slack', 'Webhook', '登录日志']
  const tabs = main.getByRole('tablist').getByRole('tab')
  const destinations = ['/system/notification/email', '/system/notification/slack', '/system/notification/webhook', '/system/login-log']
  assert.deepEqual(await tabs.allTextContents(), labels)
  assert.equal(await tabs.last().getAttribute('aria-selected'), 'true')
  for (const [index, path] of destinations.entries()) {
    await main.getByRole('tab', {name: labels[index], exact: true}).click()
    await page.waitForURL(`${base}#${path}`)
    assert.deepEqual(await tabs.allTextContents(), labels)
    assert.equal(await tabs.nth(index).getAttribute('aria-selected'), 'true')
    assert.equal(await main.getByRole('complementary', {name: '系统管理菜单'}).count(), 0)
    assert.equal(await main.getByText('通知模板支持的变量', {exact: false}).count(), path === '/system/login-log' ? 0 : 1)
  }
})

test('login and primary navigation fit a small viewport', async t => {
  const {page} = await open(t)
  await page.setViewportSize({width: 390, height: 844})
  await page.goto(`${base}#/task`)
  await page.getByRole('heading', {name: '用户登录'}).waitFor()
  const narrow = () => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)
  assert.equal(await narrow(), true)
  const frame = await page.locator('.entry-frame').boundingBox()
  assert.equal(frame.x, 0)
  assert.equal(frame.width, 390)
  assert.ok(frame.height >= 844)
  await login(page)
  await page.getByText('fixture-task', {exact: true}).waitFor()
  assert.equal(await narrow(), true)
  await page.getByRole('button', {name: '任务日志'}).click()
  await page.getByRole('heading', {name: '任务日志'}).waitFor()
  assert.equal(await narrow(), true)
  await page.getByRole('menuitem', {name: '系统管理'}).click()
  await page.getByRole('tab', {name: '登录日志'}).click()
  await page.getByRole('heading', {name: '登录日志'}).waitFor()
  assert.equal(await narrow(), true)
})

test('admin dashboard shows task counts, Shanghai dates and paginated audit', async t => {
  const {page, requests} = await open(t)
  await login(page, '/dashboard')
  await page.getByRole('heading', {name: '运行概览'}).waitFor()
  await page.getByText(/昨日：2025-03-23（Asia\/Shanghai）/).waitFor()
  assert.match(await page.locator('.dashboard-card').filter({hasText: '昨日执行次数'}).innerText(), /6/)
  await page.getByText('fixture-login', {exact: true}).waitFor()
  await page.getByText('签名 API', {exact: true}).waitFor()
  const audit = page.getByRole('region', {name: '操作审计'})
  const loginPanel = page.getByRole('region', {name: '近期成功登录'})
  const sections = await page.locator('#audit-title, #login-title').allTextContents()
  assert.deepEqual(sections, ['操作审计', '近期成功登录'])
  assert.equal(await loginPanel.getByText('fixture-login').isVisible(), true)
  const previous = audit.getByRole('button', {name: '上一页'})
  const next = audit.getByRole('button', {name: '下一页'})
  assert.equal(await previous.isDisabled(), true)
  await next.click()
  await page.getByText('fixture-operator', {exact: true}).waitFor()
  assert.equal(await audit.getByText('签名 API').count(), 0)
  assert.equal(await next.isDisabled(), true)
  await previous.click()
  await audit.getByText('签名 API').waitFor()
  assert.equal(await audit.getByText('fixture-operator').count(), 0)
  assert.deepEqual(requests.filter(req => new URL(req.url()).pathname === '/api/system/operation-log').map(req => new URL(req.url()).searchParams.get('before_id')), [null, '4', null])
  assert.equal(requests.find(req => new URL(req.url()).pathname === '/api/system/dashboard').headers()['auth-token'], 'fixture-token')
})

test('dashboard trend exposes all seven dates and exact zero values by keyboard on mobile', async t => {
  const {page} = await open(t)
  await page.setViewportSize({width: 390, height: 844})
  await login(page, '/dashboard')
  const trend = page.getByRole('region', {name: '近 7 天执行趋势'})
  await trend.getByRole('img', {name: '近 7 天执行趋势图'}).waitFor()
  assert.equal(await trend.locator('.trend-zero').count(), 5)
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true)
  await trend.locator('summary').focus()
  await page.keyboard.press('Enter')
  const table = trend.getByRole('table')
  await table.waitFor()
  assert.equal(await table.locator('tbody tr').count(), 7)
  assert.deepEqual(await table.getByRole('row', {name: /2025-03-18/}).getByRole('cell').allTextContents(), ['0', '0', '0'])
  assert.deepEqual(await table.getByRole('row', {name: /2025-03-24.*今天/}).getByRole('cell').allTextContents(), ['6', '4', '1'])
})

test('dashboard audit keeps the selected page if cursor fetch fails', async t => {
  const {page} = await open(t)
  await page.route(url => url.pathname === '/api/system/operation-log' && url.searchParams.has('before_id'), async route => {
    await route.fulfill({json: {code: 500, message: 'fixture error'}})
  }, {times: 1})
  await login(page, '/dashboard')
  const audit = page.getByRole('region', {name: '操作审计'})
  await audit.getByText('签名 API').waitFor()
  const next = audit.getByRole('button', {name: '下一页'})
  await next.click()
  await audit.getByRole('alert').getByText('操作审计加载失败，请重试。').waitFor()
  assert.equal(await audit.getByText('第 1 页', {exact: true}).isVisible(), true)
  assert.equal(await audit.getByText('签名 API').isVisible(), true)
  assert.equal(await audit.getByRole('button', {name: '上一页'}).isDisabled(), true)
  await next.click()
  await audit.getByText('fixture-operator').waitFor()
  assert.equal(await audit.getByText('第 2 页', {exact: true}).isVisible(), true)
})
