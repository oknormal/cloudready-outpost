// Run the actual page renderer and reconciliation without a platform web view.
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import assert from 'node:assert/strict';

class Element {
  constructor(tag, data) {
    this.nodeName = tag.toUpperCase();
    this.nodeType = data === undefined ? 1 : 3;
    this.data = data;
    this.attrs = new Map();
    this.childNodes = [];
    this.classList = { contains: () => false };
  }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  getAttribute(k) { return this.attrs.get(k) ?? null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  get attributes() { return [...this.attrs].map(([name, value]) => ({ name, value })); }
  append(child) {
    if (!(child instanceof Element)) child = new Element('#text', String(child));
    child.remove();
    child.parent = this;
    this.childNodes.push(child);
  }
  insertBefore(child, at) {
    child.remove();
    child.parent = this;
    this.childNodes.splice(at ? this.childNodes.indexOf(at) : this.childNodes.length, 0, child);
  }
  remove() {
    if (this.parent) this.parent.childNodes.splice(this.parent.childNodes.indexOf(this), 1);
    this.parent = undefined;
  }
  get firstChild() { return this.childNodes[0]; }
  get nextSibling() { return this.parent?.childNodes[this.parent.childNodes.indexOf(this) + 1]; }
}
const document = {
  getElementById: () => Object.assign(new Element('main'), { querySelector() {} }),
  createElement: tag => new Element(tag),
  createElementNS: (_, tag) => new Element(tag),
  addEventListener() {},
  fonts: { load: () => ({ finally() {} }) },
};
const actions = [];
const context = { document, window: { chrome: { webview: { postMessage: value => actions.push(JSON.parse(value).act) } } }, addEventListener() {} };
const html = readFileSync(new URL('../page.html', import.meta.url), 'utf8');
const script = html.match(/<script>([\s\S]*?)<\/script>/)[1].replace('  window.outpost =', `
  draw = () => {};
  globalThis.ui = {
    render: () => el('main', {}, settings()),
    state: s => { state = s; },
    turn,
    selection: () => productFor,
    checks: checkBody,
    reconcile: change,
    question: asks,
  };
  window.outpost =`);
runInNewContext(script, context);
const fixture = JSON.parse(readFileSync(new URL('products-state.json', import.meta.url), 'utf8'));
const { ui } = context;
const all = root => [root, ...root.childNodes.flatMap(all)];
const text = root => root.nodeType === 3 ? root.data : root.childNodes.map(text).join('');
const render = () => ui.render();
const button = (label, root = render()) => all(root).find(n => n.nodeName === 'BUTTON' && (n.getAttribute('aria-label') === label || text(n) === label));
const set = a => ui.state({ ...structuredClone(fixture), settings: { ...structuredClone(fixture.settings), agents: a } });
set({ adds: true, changes: true }); ui.turn('agents');
button('Refresh installed agents').press();
assert.equal(actions.at(-1).do, 'refresh-agents');
assert.ok(text(render()).includes('Enabled Agents'));
assert.ok(button("Don't see your agent here? Any agent which supports Agent Client Protocol (ACP) can be added."));
button('Or submit a PR to add it.').press();
assert.equal(actions.at(-1).do, 'agent-list');
const a = { adds: true, changes: true, refreshing: true, off: [
 { id:'antigravity', icon:'antigravity', name:'Antigravity CLI', doing:{text:'agy acp'} },
 { id:'gemini', icon:'gemini', warning:'Gemini CLI (gemini) is legacy. We recommend using Antigravity CLI (agy) for a better experience', name:'Gemini CLI', doing:{text:'gemini --acp'} },
 { id:'custom', icon:'custom', name:'Gemini lookalike', doing:{text:''} },
] };
set(a);
assert.ok(text(render()).includes('Found Agents'));
assert.ok(text(render()).includes('Looking for installed agents…'));
const before = actions.length;
assert.equal(button('Refresh installed agents').getAttribute('aria-disabled'), 'true');
button('Refresh installed agents').press();
assert.equal(actions.length, before, 'busy refresh is suppressed without losing keyboard focus');
assert.equal(all(render()).filter(n => n.getAttribute('class') === 'held gemini-notice').length, 1, 'only recognized Gemini receives the notice');
assert.ok(text(render()).includes('Gemini CLI (gemini) is legacy. We recommend using Antigravity CLI (agy) for a better experience'));
for (const result of [{text:'No changes found'}, {text:'Found Antigravity CLI',tone:'good'}, {text:'Could not scan installed agents. Refresh to retry.',tone:'bad'}]) {
 set({...a,refreshing:false,refreshNote:result.text});
 assert.ok(text(render()).includes(result.text));
 assert.equal(button('Refresh installed agents').getAttribute('aria-disabled'), null);
}
const command = { id:'commands', label:'Command access', state:'pending', commands:[{ label:'pwd', state:'pending' },{ label:'git status',state:'asked' },{label:'outpost status',state:'blocked',policyOnly:true}, {label:'git diff --check',state:'passed'}] };
const details = ui.checks(command);
assert.equal(details.hasAttribute('open'), false);
ui.reconcile(details,ui.checks({...command,state:'active'}));
assert.equal(details.hasAttribute('open'), true, 'opens once when the command check becomes active');
details.removeAttribute('open');
const code = all(details).find(n=>n.nodeName==='CODE');
ui.reconcile(details,ui.checks({...command,state:'active'}));
assert.equal(details.hasAttribute('open'), false, 'collapsed live detail stays collapsed');
assert.equal(all(details).find(n=>n.nodeName==='CODE'),code, 'selectable command element survives updates');
ui.reconcile(details,ui.checks({...command,state:'blocked'}));
assert.equal(details.hasAttribute('open'), false);
assert.ok(text(details).includes('Policy · Blocked'));
assert.equal(text(details).includes('git diff --check'),false, 'old peer command inventories do not leak into the checklist');
assert.ok(text(ui.checks({id:'isolation',label:'Isolation',state:'unknown'})).includes('Unknown'));
set({test:{id:'test',title:'Testing Antigravity CLI',checks:[command],answers:[]}});
assert.ok(text(render()).includes('Testing Antigravity CLI'));
assert.equal(button('Refresh installed agents'), undefined, 'active test keeps its existing controls');
ui.state({...structuredClone(fixture),settings:{...structuredClone(fixture.settings),users:[{product:'secret',all:[{id:'person',name:'Private person'}]}]}});
ui.turn('permissions');
assert.equal(button('Users'),undefined);
assert.equal(text(render()).includes('Private person'),false);
assert.ok(button('Revoke local approval'), 'product local approval remains available');
console.log('Agent discovery, labels, warnings, test controls, accordion intent, selection identity, and product approvals passed');
