import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  addServerMount, createServer, discardPrismImport, getServerLogs, listServers, manageAccountLink, updateServer,
} from '../src/api.ts';

function captureRequest(t, response) {
  const fetch = t.mock.method(globalThis, 'fetch', async () => response);
  return () => {
    assert.equal(fetch.mock.callCount(), 1);
    const [url, init] = fetch.mock.calls[0].arguments;
    return { url, ...init };
  };
}

test('create sends JSON without a files field and returns the server result', async (t) => {
  const result = { worldName: 'sample', status: 'starting' };
  const request = captureRequest(t, Response.json(result, { status: 201 }));
  const config = { worldName: 'sample', type: 'forge', enableRcon: false, mods: [] };
  assert.deepEqual(await createServer({ ...config, files: [] }), result);
  const { url, method, headers, body } = request();
  assert.equal(url, '/api/servers');
  assert.equal(method, 'POST');
  assert.equal(headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(body), config);
});

test('mod updates separate the revision and selection from the uploaded JARs', async (t) => {
  const request = captureRequest(t, Response.json({ status: 'updated' }));
  const files = [new File(['one'], 'one.jar'), new File(['two'], 'two.jar')];
  const changes = { expectedUpdatedAt: '2026-01-01T00:00:00Z', mods: [] };
  await updateServer({ worldName: 'sample', ...changes, files });
  const { url, method, headers, body } = request();
  assert.equal(url, '/api/servers/sample');
  assert.equal(method, 'PATCH');
  assert.equal(headers['X-Mcrun-Upload'], '1');
  assert.equal(headers['Content-Type'], undefined, 'the browser sets the multipart boundary');
  assert.ok(body instanceof FormData);
  assert.deepEqual(JSON.parse(body.get('config')), changes);
  assert.deepEqual(body.getAll('files').map((file) => file.name), ['one.jar', 'two.jar']);
});

test('mount uploads encode the directory and send the raw ZIP', async (t) => {
  const request = captureRequest(t, Response.json({}));
  const zip = new File(['contents'], 'pack.zip');
  await addServerMount('sample', 'extra/items & blocks', zip);
  const { url, method, headers, body } = request();
  assert.equal(url, '/api/servers/sample/mounts?path=extra%2Fitems+%26+blocks');
  assert.equal(method, 'POST');
  assert.equal(headers['Content-Type'], 'application/zip');
  assert.equal(body, zip);
});

test('discard accepts an empty 204 response and escapes the import ID', async (t) => {
  const request = captureRequest(t, new Response(null, { status: 204 }));
  await discardPrismImport('id/part');
  const { url, method } = request();
  assert.equal(url, '/api/imports/prism/id%2Fpart');
  assert.equal(method, 'DELETE');
});

test('logs forward cancellation and preserve truncation metadata', async (t) => {
  const request = captureRequest(t, new Response('last line', { headers: { 'X-Logs-Truncated': 'true' } }));
  const { signal } = new AbortController();
  assert.deepEqual(await getServerLogs('sample', 50, signal), { text: 'last line', truncated: true });
  assert.equal(request().signal, signal);
  assert.equal(request().url, '/api/servers/sample/logs?tail=50');
});

test('JSON errors retain the server message', async (t) => {
  captureRequest(t, Response.json({ error: 'port reserved' }, { status: 409 }));
  await assert.rejects(listServers(), /port reserved/);
});

test('non-JSON errors fall back to the HTTP status', async (t) => {
  captureRequest(t, new Response('upstream error', { status: 502 }));
  await assert.rejects(listServers(), /Request failed with status 502/);
});

test('existing-account link changes require the reviewed profile tag and send it only as a header', async (t) => {
  const request = captureRequest(t, new Response(null, { status: 204 }));
  for (const action of ['reset', 'reissue', 'revoke']) {
    assert.throws(() => manageAccountLink({ action, username: 'sam', currentPassword: 'test' }), /Reopen/);
  }
  const input = { action: 'revoke', username: 'sam', currentPassword: 'test' };
  await manageAccountLink(input, '"reviewed"');
  const { headers, body } = request();
  assert.equal(headers['If-Match'], '"reviewed"');
  assert.equal(headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(body), input);
});
