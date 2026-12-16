// Every Vietnamese text in the interface must go through t() and be in en.ts.
import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve(import.meta.dirname, '..', 'src');
const VI = /[ăâđêôơưàáảãạằắẳẵặầấẩẫậèéẻẽẹềếểễệìíỉĩịòóỏõọồốổỗộờớởỡợùúủũụừứửữựỳýỷỹỵ]/i;
const SKIP = new Set(['en.ts', 'mock.ts']);
// t('...') with a plain string: the only form this script can see
const CALL = /\bt\(\s*('(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*")/g;

const { default: en } = await import('file:///' + path.join(root, 'lib', 'en.ts').replaceAll('\\', '/'));
const used = new Set();
let bad = 0;
const fail = (file, text, why) => {
  bad++;
  console.log(`${path.relative(root, file)}:${text === null ? '' : text} ${why}`);
};

for (const f of fs.readdirSync(root, { recursive: true })) {
  const file = path.join(root, f);
  if (!/\.(ts|svelte)$/.test(f) || SKIP.has(path.basename(f))) continue;
  let src = fs.readFileSync(file, 'utf8');
  src = src.replace(/<!--[\s\S]*?-->/g, blank).replace(/\/\*[\s\S]*?\*\//g, blank).replace(/(^|[^:'"`\w])\/\/.*$/gm, blank);
  src = src.replace(CALL, (all, lit) => {
    const key = new Function(`return ${lit}`)();
    used.add(key);
    if (!(key in en)) fail(file, null, `no English for ${JSON.stringify(key)}`);
    return blank(all);
  });
  src.split('\n').forEach((l, i) => VI.test(l) && fail(file, i + 1, `not in t(): ${l.trim().slice(0, 110)}`));
}
for (const [k, v] of Object.entries(en)) {
  if (!used.has(k)) fail('en.ts', null, `unused: ${JSON.stringify(k)}`);
  if (typeof v !== 'string') continue;
  if (VI.test(v)) fail('en.ts', null, `still Vietnamese: ${JSON.stringify(v)}`);
  const holes = (s) => [...new Set(s.match(/\{\d\}/g) ?? [])].sort().join();
  if (holes(k) !== holes(v)) fail('en.ts', null, `different {n} in ${JSON.stringify(k)}`);
}
console.log(bad ? `${bad} problems` : `${used.size} texts, all translated`);
process.exit(bad ? 1 : 0);

function blank(s) {
  return s.replace(/[^\n]/g, ' ');
}
