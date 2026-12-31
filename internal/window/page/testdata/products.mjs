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
  };
  window.outpost =`);
runInNewContext(script, context);
const fixture = JSON.parse(readFileSync(new URL('products-state.json', import.meta.url), 'utf8'));
const { ui } = context;
const all = root => [root, ...root.childNodes.flatMap(all)];
const text = root => root.nodeType === 3 ? root.data : root.childNodes.map(text).join('');
const render = () => ui.render();
const buttons = root => all(root).filter(n => n.nodeName === 'BUTTON');
const button = (label, root = render()) => buttons(root).find(n => n.getAttribute('aria-label') === label || text(n) === label);
const press = label => { const b = button(label); assert.ok(b, `Missing ${label}`); assert.equal(b.hasAttribute('disabled'), false, label); b.press(); };
const lastAction = (verb, id) => { assert.equal(actions.at(-1)?.do, verb); assert.equal(actions.at(-1)?.id, id); };
const reset = () => { ui.state(structuredClone(fixture)); ui.turn('folders'); actions.length = 0; };
const set = updates => ui.state({ ...structuredClone(fixture), settings: { ...structuredClone(fixture.settings), ...updates } });

reset();
assert.ok(button('Products'));
assert.equal(button('Folders'), undefined);
assert.ok(button('Manage CloudReady'));
assert.ok(button('Disconnect CloudReady'));
assert.equal(button('Change Folder for CloudReady'), undefined);
ui.turn('general');
assert.equal(text(render()).includes('Product connection keys'), false);
ui.turn('folders');
press('Manage CloudReady');
assert.ok(text(render()).includes('Working folder'));
press('Change Folder for CloudReady'); lastAction('choose-folder', 'cloudready');
press('Rotate key for CloudReady');
assert.ok(text(render()).includes('Replacement code'));
const code = all(render()).find(n => n.getAttribute('id') === 'pairing-code');
code.change('ABCDE-FGHIJ');
press('Review connection'); lastAction('rotate-look', 'cloudready');
assert.equal(actions.at(-1).value, 'ABCDE-FGHIJ');
const crumbs = all(render()).find(n => n.getAttribute('aria-label') === 'Product settings');
assert.deepEqual(buttons(crumbs).map(text), ['Products', 'CloudReady']);
press('CloudReady'); lastAction('pair-cancel');
assert.ok(button('Change Folder for CloudReady'));
press('Products');
assert.ok(button('Manage CloudReady'));
press('Disconnect CloudReady');
assert.ok(text(render()).includes('Its agents will stop. Your files stay in this folder.'));
assert.equal(actions.some(a => a.do === 'disconnect-product'), false);
press('Cancel');
assert.equal(button('Disconnect product'), undefined);
press('Disconnect CloudReady'); press('Disconnect product'); lastAction('disconnect-product', 'cloudready');

reset(); press('Manage Legacy product'); lastAction('upgrade-list');
press('Use product key for Legacy product'); lastAction('upgrade-review', 'legacy');
set({ pairing: { id: 'upgrade', target: 'legacy', product: 'Legacy product', folder: '~/dev/legacy', upgrade: true } });
assert.ok(text(render()).includes('This product uses its current folder and the sandbox.'));
press('Use product key'); lastAction('pair-connect', 'upgrade');

reset(); press('Manage CloudReady');
set({ pairing: { product: 'CloudReady', target: 'cloudready', rotation: true, busy: true } });
assert.equal(button('Products', all(render()).find(n => n.getAttribute('class') === 'breadcrumbs')).hasAttribute('disabled'), true);
assert.equal(button('Cancel').hasAttribute('disabled'), true);
set({ locked: true });
assert.equal(button('Change Folder for CloudReady').hasAttribute('disabled'), true);
assert.equal(button('Rotate key for CloudReady').hasAttribute('disabled'), true);
reset(); set({ folders: [{ id: 'cloudready', name: 'CloudReady', about: '~/dev/cloudready', disconnecting: true }] });
assert.equal(button('Manage CloudReady').hasAttribute('disabled'), true);
assert.equal(button('Disconnect CloudReady'), undefined);
assert.ok(text(render()).includes('Outpost will finish disconnecting when it can reach CloudReady.'));
reset(); set({ canPair: false }); press('Manage Legacy product');
assert.equal(button('Use product key for Legacy product').hasAttribute('disabled'), true);
reset(); set({ upgrades: [{ id: 'legacy', name: 'Legacy product', why: 'Waiting for CloudReady', ready: false }] });
press('Manage Legacy product');
assert.ok(text(render()).includes('Waiting for CloudReady'));
assert.equal(button('Use product key for Legacy product').hasAttribute('disabled'), true);
reset(); press('Connect a product');
assert.ok(text(render()).includes('Pairing code'));
press('Products'); assert.ok(button('Manage CloudReady'));
press('Manage CloudReady'); press('Rotate key for CloudReady');
press('Products'); assert.ok(button('Manage CloudReady'));
press('Manage CloudReady'); press('Rotate key for CloudReady');
ui.turn('folders'); assert.ok(button('Manage CloudReady'));
reset(); set({ folders: [{ id: '', name: 'All products', about: '~/dev' }] });
press('Manage All products'); assert.ok(button('Change Folder for All products'));
press('Products'); assert.ok(button('Manage All products'));
console.log('Products list, management, key controls, breadcrumbs, confirmations, and disabled states passed');

reset(); press('Manage CloudReady'); press('Rotate key for CloudReady');
all(render()).find(n => n.getAttribute('id') === 'pairing-code').change('STALE-CODE');
const actionCount = actions.length;
press('Products');
assert.equal(actions.slice(actionCount).some(a => a.do === 'pair-connect' || a.do === 'rotate-look'), false, 'navigation never submits a draft');
press('Manage CloudReady'); press('Rotate key for CloudReady');
assert.equal(all(render()).find(n => n.getAttribute('id') === 'pairing-code').value, '', 'obsolete draft is cleared');
set({ locked:true, pairing:{id:'review',product:'CloudReady',target:'cloudready',rotation:true} });
assert.equal(button('Replace key').hasAttribute('disabled'),true, 'locked review cannot connect');
set({ folders:[], pairing:{id:'review',product:'CloudReady',target:'cloudready',rotation:true} });
assert.equal(button('Replace key'), undefined, 'a vanished target cannot be connected');
assert.ok(text(render()).includes('This product is no longer connected.'));
press('Back to Products'); lastAction('pair-cancel');
console.log('Draft clearing, locked reviews, and vanished product safeguards passed');
