// Sends a file with its progress. fetch can't tell how far an upload is, and the client's time limit is too
// short for large files.
import { refusal, UnreachableError } from './client';

interface UploadOptions {
  /** Runs with how much is sent, from 0 to 1. At 1, the server still works on it. */
  onprogress?: (part: number) => void;
  signal?: AbortSignal;
}

/** Posts the file as it is, and returns the answer. It throws the same errors as call. */
export function upload<T>(
  path: string,
  file: Blob,
  { onprogress, signal }: UploadOptions = {},
): Promise<T> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    const abort = () => request.abort();
    request.open('POST', path);
    request.setRequestHeader('Content-Type', 'application/octet-stream');
    request.upload.onprogress = ({ loaded, total }) => onprogress?.(total ? loaded / total : 0);
    request.upload.onload = () => onprogress?.(1);
    request.onload = () => {
      const body = parse(request.responseText);
      if (request.status >= 200 && request.status < 300) resolve(body as T);
      else reject(refusal(request.status, body));
    };
    request.onerror = () => reject(new UnreachableError());
    request.onabort = () => reject(new DOMException('The upload was canceled.', 'AbortError'));
    request.onloadend = () => signal?.removeEventListener('abort', abort);
    signal?.addEventListener('abort', abort);
    request.send(file);
    if (signal?.aborted) abort();
  });
}

function parse(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}
