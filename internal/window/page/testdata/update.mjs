// Run the actual page renderer and reconciliation without a platform web view.
import { runInNewContext } from 'node:vm';
import assert from 'node:assert/strict';
import { all, Element, script as source } from './dom.mjs';

const document = {
  getElementById: () => new Element('main'),
  createElement: tag => new Element(tag),
  addEventListener() {},
  fonts: { load: () => ({ finally() {} }) },
};
const context = { document, window: {}, addEventListener() {} };
const script = source.replace('  window.outpost =', `
  globalThis.renderVersion = (update) => {
    state = { settings: { update, limit: 1, mostAgents: 5, off: true, upgrades: [] } };
    return pages.general.parts().childNodes.find(n => n.getAttribute('key') === 'version');
  };
  globalThis.reconcile = change;
  window.outpost =`);
runInNewContext(script, context);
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
