import { readOpenVPN } from './openvpn';
const client =
  'tls-client\nproto udp6\nremote 2001:db8::1 1194\nifconfig 10.77.0.2 10.77.0.1\ndev mt0\ntun-mtu 1350';
it('reads point to point network settings only', () => {
  expect(readOpenVPN(client)).toMatchObject({
    role: 'client',
    mode: 'openvpn-udp',
    addr: '[2001:db8::1]:1194',
    mtu: 1350,
  });
  expect(
    readOpenVPN(
      'tls-server\nproto tcp4-server\nlocal 0.0.0.0\nlport 443\ndev mt1\nifconfig 10.0.0.1 10.0.0.2\ntls-crypt tls-crypt.key',
    ),
  ).toMatchObject({ role: 'server', mode: 'openvpn-tcp', tlsCrypt: true });
});
it.each([
  'up run.sh',
  '<key>',
  'key private.pem',
  'redirect-gateway',
  'remote 1.2.3.4 443',
  'tls-server',
  'tls-crypt other.key',
  'script-security 2',
])('rejects unsupported directive %s', (line) => {
  expect(() => readOpenVPN(client + '\n' + line)).toThrow();
});
