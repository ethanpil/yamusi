/** Copies the text of a field. Returns false if the browser refuses. Then the text is selected at least. */
export async function copyFrom(field: HTMLInputElement | HTMLTextAreaElement): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(field.value);
    return true;
  } catch {
    // Browsers only offer the clipboard over HTTPS. The old way works without.
    const before = document.activeElement;
    field.focus({ preventScroll: true });
    field.select();
    const copied = document.execCommand('copy');
    if (copied && before instanceof HTMLElement) before.focus({ preventScroll: true });
    return copied;
  }
}
