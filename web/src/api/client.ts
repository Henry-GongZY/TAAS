import type { FileEntry, FileInfoResponse, ListResponse, StatusResponse } from '../types/api';

class ApiError extends Error {
  status: number;

  constructor(message: string, status: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

async function request<T>(input: string, init?: RequestInit): Promise<T> {
  const res = await fetch(input, init);
  if (!res.ok) {
    let message = `请求失败 (${res.status})`;
    try {
      const data = (await res.json()) as { error?: string };
      if (data.error) {
        message = data.error;
      }
    } catch {
      // ignore non-JSON error body
    }
    throw new ApiError(message, res.status);
  }
  return (await res.json()) as T;
}

export const api = {
  getStatus(): Promise<StatusResponse> {
    return request<StatusResponse>('/api/status');
  },

  listFiles(dir: string): Promise<ListResponse> {
    const qs = dir ? `?dir=${encodeURIComponent(dir)}` : '';
    return request<ListResponse>(`/api/files${qs}`);
  },

  getFileInfo(path: string): Promise<FileInfoResponse> {
    return request<FileInfoResponse>(`/api/files/info?path=${encodeURIComponent(path)}`);
  },

  downloadUrl(path: string): string {
    return `/api/files/download?path=${encodeURIComponent(path)}`;
  },

  createDir(path: string): Promise<{ path: string }> {
    return request<{ path: string }>('/api/dirs', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path }),
    });
  },

  rename(from: string, to: string): Promise<{ from: string; to: string }> {
    return request<{ from: string; to: string }>('/api/rename', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ from, to }),
    });
  },

  deleteEntry(path: string): Promise<{ deleted: boolean }> {
    return request<{ deleted: boolean }>(`/api/files?path=${encodeURIComponent(path)}`, {
      method: 'DELETE',
    });
  },

  uploadFile(dir: string, file: File, onProgress?: (percent: number) => void): Promise<FileEntry> {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open('POST', '/api/files/upload');

      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable && onProgress) {
          onProgress(Math.round((ev.loaded / ev.total) * 100));
        }
      };

      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            resolve(JSON.parse(xhr.responseText) as FileEntry);
          } catch {
            reject(new Error('无法解析上传响应'));
          }
          return;
        }
        try {
          const data = JSON.parse(xhr.responseText) as { error?: string };
          reject(new ApiError(data.error || `上传失败 (${xhr.status})`, xhr.status));
        } catch {
          reject(new ApiError(`上传失败 (${xhr.status})`, xhr.status));
        }
      };

      xhr.onerror = () => reject(new Error('网络错误，上传失败'));

      const form = new FormData();
      form.append('dir', dir);
      form.append('file', file);
      xhr.send(form);
    });
  },
};
