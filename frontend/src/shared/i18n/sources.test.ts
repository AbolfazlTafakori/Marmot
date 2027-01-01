// Guards the rule that interface text lives under shared/i18n only.
const sources: Record<string, string> = import.meta.glob(
  ['../../{app,features,shared}/**/*.{ts,tsx}', '!**/*.test.{ts,tsx}', '!**/schema.d.ts'],
  {
    query: '?raw',
    import: 'default',
    eager: true,
  },
);

const found = (pattern: RegExp, skip: (path: string) => boolean) =>
  Object.entries(sources)
    .filter(([path]) => !skip(path))
    .flatMap(([path, text]) =>
      text.split('\n').flatMap((line, n) => (pattern.test(line) ? [`${path}:${String(n + 1)}`] : [])),
    );
// Files of this folder are listed as "./...".
const isText = (path: string) => path.startsWith('./');

describe('interface text', () => {
  it('reads the sources it guards', () => {
    expect(Object.keys(sources).length).toBeGreaterThan(30);
  });
  it('has no Persian outside shared/i18n', () => {
    expect(found(/[\u0621-\u064A\u067E-\u06CC]{2}/, isText)).toEqual([]);
  });
  it('picks no wording by language outside shared/i18n', () => {
    expect(found(/\b(fa|isFa) \?(?!\?)|locale === '(fa|en)' \?/, isText)).toEqual([]);
  });
  it('spells tunnel one way in Persian', () => {
    expect(found(/تانل/, () => false)).toEqual([]);
  });
});
