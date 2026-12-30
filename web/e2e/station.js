// A radio station without the internet: silence that never ends, with a title that tests can change.
import { once } from 'node:events';
import { createServer } from 'node:http';
import { networkInterfaces } from 'node:os';

/** Bytes between two titles. */
const interval = 8000;
/** A frame of silence: MPEG 1 Layer III, 128 kbit/s, 44.1 kHz, stereo. */
const frame = Buffer.concat([Buffer.from([0xff, 0xfb, 0x90, 0x64]), Buffer.alloc(413)]);
const silence = Buffer.concat(Array(interval).fill(frame)); // Whole frames and whole intervals

/**
 * Starts the station. Yamusi refuses loopback addresses, so it needs another address of this computer.
 * Returns null if there is none.
 */
export async function startStation() {
  const addresses = Object.values(networkInterfaces()).flat();
  const host = addresses.find(
    ({ family, internal, address }) => family === 'IPv4' && !internal && !address.startsWith('169.254.'),
  )?.address;
  if (!host) return null;

  let title = '';
  const server = createServer((request, response) => {
    if (request.url === '/silent') {
      request.socket.destroy();
      return;
    }
    response.writeHead(200, {
      'Content-Type': 'audio/mpeg',
      'icy-name': 'Harbor FM',
      'icy-metaint': `${interval}`,
    });
    let at = 0;
    const send = () => {
      const text = Buffer.from(`StreamTitle='${title}';`);
      const block = Buffer.alloc(1 + Math.ceil(text.length / 16) * 16);
      block[0] = Math.ceil(text.length / 16);
      text.copy(block, 1);
      response.write(Buffer.concat([silence.subarray(at, at + interval), block]));
      at = (at + interval) % silence.length;
    };
    send();
    const timer = setInterval(send, 250);
    response.on('close', () => clearInterval(timer));
  });
  server.listen(0, host);
  await once(server, 'listening');
  return {
    url: `http://${host}:${server.address().port}`,
    play: (text) => (title = text),
    stop() {
      server.closeAllConnections();
      server.close();
    },
  };
}
