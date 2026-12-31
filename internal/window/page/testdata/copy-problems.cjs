const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const source = fs.readFileSync('page.html', 'utf8');
new vm.Script(source.split('<script>')[1].split('</script>')[0]);
const helpers = source.slice(source.indexOf('  async function copyProblems('), source.indexOf('  const wordOf'));
let selection, restored = 0, draws = 0, clipboard = [];
const nodes = [];
const el = (tag, attrs, ...children) => {
  const node = { tag, attrs, children: children.flat(10).filter(Boolean), value: '',
    focus() {}, select() { selection = this.value; }, remove() { nodes.splice(nodes.indexOf(this), 1); } };
  return node;
};
const document = { activeElement: { focus() { restored++; } }, execCommand(command) {
  assert.equal(command, 'copy');
  clipboard.push(selection);
  return true;
} };
const navigator = {};
const context = vm.createContext({ document, navigator, el,
  root: { append(node) { nodes.push(node); } },
  button: (cls, text, press) => ({ tag: 'button', text, press }),
  draw() { draws++; }, wrong() {}, answers() {},
});
vm.runInContext('let copiedProblems;\n' + helpers + '\nglobalThis.render = asks;', context);
const walk = (node) => [node, ...(node.children ?? []).flatMap(walk)];
const render = (problems) => context.render({ id: 'test', title: 'Agent test', checks: [], answers: [], problems });
const button = (tree) => walk(tree).find((n) => n.text === 'Copy problems');

(async () => {
  assert.equal(button(render('')), undefined, 'no copy button without problems');
  await button(render('safe report while testing')).press();
  assert.deepEqual(clipboard, ['safe report while testing']);
  assert.equal(restored, 1);
  assert.equal(nodes.length, 0, 'temporary field is removed');
  assert.ok(walk(render('safe report while testing')).some((n) => n.children?.includes('Problems copied')));
  assert.ok(!walk(render('new problem')).some((n) => n.children?.includes('Problems copied')), 'feedback resets as new problems arrive');

  document.execCommand = () => { throw Error('unsupported'); };
  navigator.clipboard = { async writeText(text) { clipboard.push(text); } };
  await button(render('safe final report')).press();
  assert.equal(clipboard.at(-1), 'safe final report', 'Clipboard API fallback receives only the report');

  document.execCommand = () => false;
  navigator.clipboard = { async writeText() { throw Error('denied'); } };
  await button(render('safe manual report')).press();
  const manual = walk(render('safe manual report')).find((n) => n.tag === 'textarea');
  assert.equal(manual.value, 'safe manual report');
  assert.equal(manual.attrs.readonly, true);
  assert.ok(walk(render('safe manual report')).some((n) => n.children?.includes('Copy failed. Select the text below and copy it.')));
  assert.equal(nodes.length, 0);
  assert.equal(restored, 3);
  assert.equal(draws, 3);
  console.log('Copy problems: rendering, selection copy, API fallback, manual fallback, and evolving reports passed');
})().catch((err) => { console.error(err); process.exitCode = 1; });
