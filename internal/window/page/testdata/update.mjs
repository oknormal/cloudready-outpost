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
  getElementById: () => new Element('main'),
  createElement: tag => new Element(tag),
  addEventListener() {},
  fonts: { load: () => ({ finally() {} }) },
};
const context = { document, window: {}, addEventListener() {} };
const html = readFileSync(new URL('../page.html', import.meta.url), 'utf8');
const script = html.match(/<script>([\s\S]*?)<\/script>/)[1].replace('  window.outpost =', `
  globalThis.renderVersion = (update) => {
    state = { settings: { update, limit: 1, mostAgents: 5, off: true, upgrades: [] } };
    return pages.general.parts().childNodes.find(n => n.getAttribute('key') === 'version');
  };
  globalThis.reconcile = change;
  window.outpost =`);
runInNewContext(script, context);
const all = root => [root, ...root.childNodes.flatMap(all)];
const find = (root, tag) => all(root).find(n => n.nodeName === tag.toUpperCase());
const update = { version: '0.6.0', text: 'Downloading update', phase: 'downloading', downloaded: 4, total: 8 };
const row = context.renderVersion(update);
assert.equal(find(row, 'progress').getAttribute('value'), '4');
assert.equal(find(row, 'progress').getAttribute('max'), '8');
assert.equal(find(row, 'progress').getAttribute('aria-label'), 'Update download');
context.reconcile(row, context.renderVersion({ ...update, downloaded: 7 }));
assert.equal(find(row, 'progress').getAttribute('value'), '7');
context.reconcile(row, context.renderVersion({ ...update, total: 0 }));
assert.equal(find(row, 'progress').hasAttribute('value'), false);
for (const phase of ['looking', 'checking', 'installing']) {
  context.reconcile(row, context.renderVersion({ ...update, phase }));
  assert.equal(find(row, 'progress'), undefined);
  assert.equal(find(row, 'i').getAttribute('class'), 'update-spinner');
  assert.equal(find(row, 'i').getAttribute('aria-hidden'), 'true');
}
context.reconcile(row, context.renderVersion({ version: '0.6.0', text: 'Download failed', offered: true, checks: true }));
assert.equal(find(row, 'progress'), undefined);
assert.equal(find(row, 'i'), undefined);
assert.equal(all(row).filter(n => n.nodeName === 'BUTTON').length, 2);
console.log('Version row progress, phase transitions, and failure recovery passed');

context.reconcile(row, context.renderVersion({ ...update, file: 'program', downloaded: 1, total: 10 }));
assert.equal(find(row, 'progress').getAttribute('value'), '1', 'the next file restarts the bar');
context.reconcile(row, context.renderVersion({ ...update, downloaded: 99 }));
assert.equal(find(row, 'progress').getAttribute('value'), '8', 'progress never exceeds the file total');
context.reconcile(row, context.renderVersion({ ...update, total: -1 }));
assert.equal(find(row, 'progress').hasAttribute('value'), false, 'unusable size is indeterminate');
context.reconcile(row, context.renderVersion({ version: '0.7.0', text: 'Up to date', checks: true }));
assert.equal(find(row, 'progress'), undefined);
assert.equal(find(row, 'i'), undefined);
console.log('Successive files, unusable lengths, capped bytes, lookup and completed version passed');
