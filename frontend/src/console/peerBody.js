export function peerBody(p) {
  return Object.fromEntries(
    [
      'id',
      'publicKey',
      'weight',
      'sourceIPs',
      'quotaBytes',
      'rateBps',
      'ipv4Pool',
      'ipv6Pool',
      'ipv6Subnet',
      'endpoints',
    ]
      .filter((k) => p[k] !== undefined)
      .map((k) => [k, p[k]]),
  );
}
