import assert from 'node:assert/strict'
import { access, readFile } from 'node:fs/promises'
import test from 'node:test'

test('distribution retains original attribution and npm notices', async () => {
  for (const [src, dest] of [['LICENSE', 'LICENSE.txt'], ['NOTICE', 'NOTICE.txt'], ['docs/licenses/npm/NOTICES.txt', 'THIRD-PARTY-NOTICES.txt']]) {
    assert.deepEqual(await readFile(new URL('../dist/' + dest, import.meta.url)), await readFile(new URL('../../../' + src, import.meta.url)))
  }
})

test('production entry loads generated CSS and JS under the Go public mount', async () => {
  const dist = new URL('../dist/', import.meta.url)
  const html = await readFile(new URL('index.html', dist), 'utf8')
  assert.match(html, /<script type="module"[^>]*src="\/public\/static\//)
  assert.match(html, /<link rel="stylesheet"[^>]*href="\/public\/static\//)
  for (const [, file] of html.matchAll(/(?:href|src)="\/public\/(static\/[^"#?]+)"/g)) {
    await access(new URL(file, dist))
  }
})
