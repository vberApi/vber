// Builds dist/esm (ES modules) and dist/cjs (CommonJS), each with its own declarations so both
// `import` and `require` consumers get types in the right module format, with tsc only.
import { execFileSync } from 'node:child_process';
import { rmSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const tsc = resolve(root, 'node_modules/typescript/bin/tsc');
const run = (...args) => execFileSync(process.execPath, [tsc, ...args], { cwd: root, stdio: 'inherit' });

rmSync(resolve(root, 'dist'), { recursive: true, force: true });
// The core uses Web APIs only; src/node.ts is the one file typed against Node.
run('-p', 'tsconfig.json', '--outDir', 'dist/esm');
run('-p', 'tsconfig.json', '--outDir', 'dist/cjs', '--module', 'CommonJS', '--moduleResolution', 'Node10');
writeFileSync(resolve(root, 'dist/esm/package.json'), '{ "type": "module" }\n');
writeFileSync(resolve(root, 'dist/cjs/package.json'), '{ "type": "commonjs" }\n');
console.log('built dist/esm and dist/cjs');
