// copyText puts text on the clipboard and says whether that worked.
//
// navigator.clipboard exists only on a secure page (HTTPS or localhost), and
// IBRAMENU is often opened over plain HTTP on a network address. There the
// older way still works: select the text in a field that is not shown and ask
// the browser to copy the selection.
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext !== false) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Refused, for example by a permission. Try the older way.
  }
  const field = document.createElement("textarea");
  field.value = text;
  field.setAttribute("readonly", "");
  field.setAttribute("aria-hidden", "true");
  field.style.position = "fixed";
  field.style.top = "0";
  field.style.left = "-9999px";
  document.body.appendChild(field);
  const focused = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  try {
    field.focus();
    field.select();
    field.setSelectionRange(0, text.length);
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    field.remove();
    focused?.focus();
  }
}

// selectText marks an element's text, so that the person can copy it with the
// keyboard where the browser allowed neither way above.
export function selectText(element: HTMLElement | null) {
  const selection = window.getSelection();
  if (!element || !selection) return;
  const range = document.createRange();
  range.selectNodeContents(element);
  selection.removeAllRanges();
  selection.addRange(range);
}
