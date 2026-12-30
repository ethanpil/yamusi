/** Saves what an address of this server has. The name is only for a blob, because the server names its files. */
export function download(href: string, name = ''): void {
  const link = document.createElement('a');
  link.href = href;
  link.download = name;
  link.click();
}

/** Saves a text as a file. */
export function downloadText(text: string, name: string): void {
  const href = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
  download(href, name);
  setTimeout(() => URL.revokeObjectURL(href), 60_000); // Some browsers read it only after a question.
}
