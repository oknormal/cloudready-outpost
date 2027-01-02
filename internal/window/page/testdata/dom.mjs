// A small DOM, so that the script of the page runs in Node as it is, without a web view.
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';

export class Element {
  constructor(tag, data) {
    this.nodeName = tag.toUpperCase();
    this.nodeType = data === undefined ? 1 : 3;
    this.data = data;
    this.attrs = new Map();
    this.childNodes = [];
    this.style = {};
    this.classList = { contains: (name) => this.className.split(' ').includes(name), toggle() {} };
  }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  getAttribute(k) { return this.attrs.get(k) ?? null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  get attributes() { return [...this.attrs].map(([name, value]) => ({ name, value })); }
  get className() { return this.getAttribute('class') ?? ''; }
  get type() { return this.getAttribute('type') ?? ''; }
  get disabled() { return this.hasAttribute('disabled'); }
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
  get parentElement() { return this.parent; }
  /** Only what the page looks for: a tag, `[key]` or `[key=…]`. All else isn't there. */
  matches(selector) { return selector === '[key]' ? this.hasAttribute('key') : selector === `[key=${this.getAttribute('key')}]` || this.nodeName === selector.toUpperCase(); }
  querySelector(selector) { return this.querySelectorAll(selector)[0] ?? null; }
  querySelectorAll(selector) { return all(this).slice(1).filter((n) => n.nodeType === 1 && n.matches(selector)); }
  closest(selector) { return this.matches(selector) ? this : this.parent?.closest(selector); }
  /** As if each section and each row were one pixel high. */
  get offsetTop() {
    let root = this;
    while (root.parent) root = root.parent;
    const before = all(root);
    return before.slice(0, before.indexOf(this)).filter((n) => ['HEADER', 'SECTION', 'DIV'].includes(n.nodeName)).length;
  }
  focus() {}
  scrollIntoView() { this.scrolled = (this.scrolled ?? 0) + 1; }
  scrollTo() {}
  getBoundingClientRect() { return { height: this.height ?? 300 }; }
}

export const all = (root) => [root, ...root.childNodes.flatMap(all)];
export const text = (root) => root.nodeType === 3 ? root.data : root.childNodes.map(text).join('');
export const script = readFileSync(new URL('../page.html', import.meta.url), 'utf8').match(/<script>([\s\S]*?)<\/script>/)[1];

/** One of the two windows with the whole page in it. Time only goes on with `clock`. */
export function open(apart) {
  const root = new Element('main'), heard = {}, said = [], clock = { now: 0 };
  root.setAttribute('class', apart ? 'apart' : '');
  const window = { chrome: { webview: { postMessage: (value) => said.push(JSON.parse(value)) } } };
  const document = {
    getElementById: () => root, activeElement: root, fonts: { load: () => ({ finally() {} }) },
    createElement: (tag) => new Element(tag), createElementNS: (_, tag) => new Element(tag),
    addEventListener: (what, does) => { (heard[what] ??= []).push(does); },
  };
  runInNewContext(script, { document, window, addEventListener() {}, scrollTo() {}, innerWidth: 1000, performance: { now: () => clock.now } });
  return {
    root, said, clock, page: window.outpost,
    acts: () => said.splice(0).filter((one) => one.act).map(({ act }) => [act.do, act.id, act.value].filter(Boolean).join(' ')),
    button: (label) => all(root).find((n) => n.nodeName === 'BUTTON' && (n.getAttribute('aria-label') === label || text(n) === label)),
    /** What the mouse does: it gets what is there now, and not what was there before. */
    click(target) { for (const does of heard.click) does({ target }); },
  };
}
