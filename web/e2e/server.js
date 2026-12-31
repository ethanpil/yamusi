// Starts the real program with simulated receivers, an empty data directory, and free ports.
import { spawn } from 'node:child_process';
import { createSocket } from 'node:dgram';
import { once } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createMusic } from './music.js';

const program = fileURLToPath(new URL('../../bin/yamusi', import.meta.url));

export const password = 'correct horse battery';

export async function startYamusi() {
  const directory = mkdtempSync(join(tmpdir(), 'yamusi-e2e-'));
  const children = [];
  let log = '';

  function run(args, env = {}) {
    const inherited = Object.entries(process.env).filter(([name]) => !name.startsWith('YAMUSI_'));
    const child = spawn(program, args, {
      env: { ...Object.fromEntries(inherited), ...env },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    child.on('error', (error) => (log += `${error.message}\n`));
    for (const stream of [child.stdout, child.stderr]) stream.on('data', (text) => (log += text));
    children.push(child);
  }

  async function stop() {
    for (const child of children.reverse()) {
      if (child.pid === undefined || child.exitCode !== null || child.signalCode !== null) continue;
      child.kill();
      await once(child, 'exit');
    }
    rmSync(directory, { recursive: true, force: true });
  }

  try {
    const music = join(directory, 'music');
    createMusic(music);
    const receivers = await freePair();
    const port = await freePort('127.0.0.1');
    const url = `http://127.0.0.1:${port}`;
    // The second receiver has its own address on Linux only.
    const second = process.platform === 'linux' ? '127.0.0.2' : '127.0.0.1';

    run(['simulate', '-port', `${receivers}`, '-link-delay', '200ms', '-power-on-delay', '100ms']);
    await until(() => answers(`http://127.0.0.1:${receivers}/YamahaExtendedControl/v1/system/getDeviceInfo`));
    run(['serve'], {
      YAMUSI_HTTP_ADDR: `127.0.0.1:${port}`,
      YAMUSI_EVENT_PORT: `${await freeUdpPort()}`,
      YAMUSI_DATA_DIR: join(directory, 'data'),
      YAMUSI_MUSIC_DIRS: music,
      YAMUSI_DISCOVERY: 'false',
      YAMUSI_RECEIVERS: `127.0.0.1:${receivers},${second}:${receivers + 1}`,
      YAMUSI_ADMIN_PASSWORD: password,
    });
    await until(() => answers(`${url}/health`));
    return { url, music, stop, log: () => log };
  } catch (error) {
    await stop();
    throw new Error(`${error.message}\n${log}`);
  }
}

async function answers(url) {
  try {
    return (await fetch(url)).ok;
  } catch {
    return false;
  }
}

/** Waits until check returns something true, and returns it. */
export async function until(check, what = 'yamusi to start', timeoutMs = 15_000) {
  const end = Date.now() + timeoutMs;
  for (;;) {
    const result = await check();
    if (result) return result;
    if (Date.now() > end) throw new Error(`Waited too long for ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

async function freePort(host, port = 0) {
  const server = createServer().listen(port, host);
  await once(server, 'listening');
  const found = server.address().port;
  server.close();
  await once(server, 'close');
  return found;
}

/** The simulator uses a port and the next one. */
async function freePair() {
  for (let tries = 0; tries < 20; tries++) {
    try {
      const port = await freePort('0.0.0.0');
      await freePort('0.0.0.0', port + 1);
      return port;
    } catch {
      // Taken. Try another one.
    }
  }
  throw new Error('Found no free ports');
}

async function freeUdpPort() {
  const socket = createSocket('udp4');
  socket.bind(0);
  await once(socket, 'listening');
  const { port } = socket.address();
  socket.close();
  return port;
}
