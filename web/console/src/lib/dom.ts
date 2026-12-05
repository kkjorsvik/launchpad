export type Child = Node | string | number | null | undefined | false | readonly Child[];

export interface Props {
  class?: string;
  /** Plain text content. Always set as text, never parsed as HTML. */
  text?: string;
  attrs?: Record<string, string>;
  on?: Partial<Record<keyof HTMLElementEventMap, (event: Event) => void>>;
}

const forbiddenAttribute = /^(on|style$|srcdoc$|formaction$)/i;
const safeHref = /^(#\/?[\w\-./?=&%:~,+@]*|\/(?!\/)[\w\-./?=&%:~,+@#]*)$/;

/**
 * Creates an element. There is deliberately no way to pass HTML: every string
 * becomes a text node, so values that originate from reporters, pipelines or
 * other users can never be interpreted as markup. Event-handler attributes,
 * inline styles (blocked by the page's CSP anyway) and non-local links are
 * refused.
 */
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, props: Props | null = null, ...children: Child[]): HTMLElementTagNameMap[K] {
  const element = document.createElement(tag);
  if (props) {
    if (props.class) element.className = props.class;
    if (props.text !== undefined) element.textContent = props.text;
    for (const [name, value] of Object.entries(props.attrs ?? {})) {
      if (forbiddenAttribute.test(name)) throw new Error(`Attribute ${name} is not allowed`);
      if (name === "href" && !safeHref.test(value)) throw new Error("Only same-origin links are allowed");
      element.setAttribute(name, value);
    }
    for (const [name, handler] of Object.entries(props.on ?? {})) {
      if (handler) element.addEventListener(name, handler);
    }
  }
  append(element, children);
  return element;
}

export function append(parent: Node, children: readonly Child[]): void {
  for (const child of children) {
    if (child === null || child === undefined || child === false) continue;
    if (Array.isArray(child)) append(parent, child as readonly Child[]);
    else if (child instanceof Node) parent.appendChild(child);
    else parent.appendChild(document.createTextNode(String(child)));
  }
}

/** Replaces all children of `parent`. */
export function mount(parent: Element, ...children: Child[]): void {
  parent.replaceChildren();
  append(parent, children);
}
