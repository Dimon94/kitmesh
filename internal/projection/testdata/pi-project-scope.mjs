import assert from 'node:assert/strict';
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { pathToFileURL } from 'node:url';

const [ext, source, a, b, index, ...files] = process.argv.slice(2);
const outside = process.cwd();
const cfgPath = path.join(process.env.PI_CODING_AGENT_DIR, path.basename(source));
const original = JSON.parse(readFileSync(source, 'utf8'));
const hooks = {};
(await import(pathToFileURL(ext))).default({ on: (name, run) => { hooks[name] = run; } });

async function verify(cwd, files, expected, action) {
  const systemPromptOptions = { cwd, skills: files.map(filePath => ({ filePath })) };
  await hooks.before_agent_start({ systemPromptOptions }, { cwd });
  assert.deepEqual(systemPromptOptions.skills.map(s => s.filePath), expected);
  assert.equal((await hooks.input({ text: '/skill:foo' }, { cwd })).action, action);
}

for (const [scope, cwd, expected, action] of [
  ['project-A', a, [...files.slice(3), index], 'handled'],
  ['project-B-with-shared-prefix', b, files.slice(0, -1), 'continue'],
  ['outside', outside, files, 'continue'],
]) test(scope, async () => {
  const bSkill = files.at(-1);
  const cfg = {
    ...original,
    skills: { ...original.skills, [bSkill]: 'manualOnly' },
    skillMeta: { ...original.skillMeta, [bSkill]: { name: 'foo', projectRoot: b } },
  };
  writeFileSync(cfgPath, JSON.stringify(cfg));
  await verify(cwd, files, expected, action);
});

for (const [label, projectRoot] of [
  ['missing', undefined], ['empty', ''], ['blank', '  '], ['null', null], ['numeric', 42],
]) test(`invalid projectRoot: ${label}`, async () => {
  const bad = path.join(outside, 'invalid', 'SKILL.md');
  const cfg = {
    ...original,
    skills: { [bad]: 'disabled', ...original.skills },
    skillMeta: { [bad]: { name: 'foo', projectRoot }, ...original.skillMeta },
  };
  writeFileSync(cfgPath, JSON.stringify(cfg));
  await verify(outside, [bad, ...files], [bad, ...files], 'continue');
  await verify(a, [bad, ...files], [bad, ...files.slice(3), index], 'handled');
});

test('project root ending in a separator', async () => {
  const [file] = files;
  const cfg = {
    ...original,
    skillMeta: { ...original.skillMeta, [file]: { name: 'alpha', projectRoot: path.parse(a).root } },
  };
  writeFileSync(cfgPath, JSON.stringify(cfg));
  await verify(b, files, files.slice(1), 'continue');
});
