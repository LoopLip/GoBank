import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';

const smoke = process.argv[2] === '--smoke';
const secret = () => randomBytes(32).toString('hex');
const suffix = secret().slice(0, 12);
const env = { ...process.env };
const args = ['compose'];
if (smoke) {
  args.push('-p', 'gobank-smoke-' + suffix);
  Object.assign(env, {
    POSTGRES_PASSWORD: secret(), APP_DB_PASSWORD: secret(), JWT_SECRET: secret(),
    HTTP_PORT: '0', COMPOSE_PROFILES: ''
  });
}
const compose = (cmd, input) => execFileSync('docker', [...args, ...cmd], {
  env, input, encoding: 'utf8', stdio: ['pipe', 'pipe', 'inherit']
}).trim();

async function run() {
  const port = compose(['port', 'api', '8080']).split(':').at(-1);
  const base = 'http://127.0.0.1:' + port + '/api/v1';
  async function request(path, token, body, key, expected = 200) {
    const headers = { 'Content-Type': 'application/json' };
    if (token) headers.Authorization = 'Bearer ' + token;
    if (key) headers['Idempotency-Key'] = key;
    const resp = await fetch(base + path, {
      method: body === undefined ? 'GET' : 'POST',
      headers, body: JSON.stringify(body), signal: AbortSignal.timeout(15000)
    });
    const data = await resp.json();
    assert.equal(resp.status, expected, path + ' ' + resp.status + ' ' + (data.code || ''));
    return data;
  }
  const adminEmail = 'admin-' + suffix + '@example.org';
  const adminPass = secret();
  compose(['run', '--rm', '--no-deps', '-T', 'migrations', 'admin', adminEmail], adminPass + '\n');
  const login = async (email, password) =>
    (await request('/auth/login', null, { email, password })).access_token;
  const admin = await login(adminEmail, adminPass);
  const password = secret();
  async function user(name) {
    const email = name + '-' + suffix + '@example.org';
    await request('/auth/register', null, { email, password }, null, 201);
    const token = await login(email, password);
    const { id } = await request('/accounts', token, {}, null, 201);
    return { token, id, email };
  }
  const a = await user('alice'), b = await user('bob');
  const balance = async u => (await request('/accounts/' + u.id + '/balance', u.token)).balance_kopecks;
  await request('/admin/accounts/' + a.id + '/top-ups', admin, { amount: 1000000 }, 'seed', 201);
  assert.equal(await balance(a), 1000000);
  const transfer = { source_account_id: a.id, destination_account_id: b.id, amount: 200000 };
  const op = await request('/transfers', a.token, transfer, 'send', 201);
  assert.deepEqual(await Promise.all([balance(a), balance(b)]), [800000, 200000]);
  assert.deepEqual(await request('/transfers', a.token, transfer, 'send'), op);
  assert.deepEqual(await Promise.all([balance(a), balance(b)]), [800000, 200000]);
  for (const u of [a, b]) {
    const history = await request('/operations', u.token);
    assert.ok(history.items.some(item => item.id === op.id));
    const statement = await request('/accounts/' + u.id + '/statement', u.token);
    const row = statement.items.find(item => item.operation_id === op.id);
    assert.equal(row.amount_delta_kopecks, u === a ? -200000 : 200000);
  }
  if (smoke) {
    await request('/admin/transfers/' + op.id + '/reversal', admin, {}, 'reverse', 201);
    assert.deepEqual(await Promise.all([balance(a), balance(b)]), [1000000, 0]);
  }
  const report = await request('/admin/reconciliation', admin);
  assert.equal(report.consistent, true);
  console.log('Reconciliation OK', a.email, b.email);
}

try {
  if (smoke) compose(['up', '--build', '-d', '--wait']);
  await run();
} finally {
  // Only the randomly named project created for this invocation is disposable.
  if (smoke) compose(['down', '--volumes']);
}
