export interface StatusResponse {
  fileCount: number;
  totalSize: number;
  chunkCount: number;
  encryptedFiles: number;
  chunkSize: number;
  encryptNew: boolean;
  hasKey: boolean;
  demo: boolean;
  backend?: string;
  chatId?: string;
}

export interface FileEntry {
  name: string;
  path: string;
  isDir: boolean;
  size: number;
  modTime: string;
  chunkCount: number;
  encrypted: boolean;
}

export interface ListResponse {
  dir: string;
  entries: FileEntry[];
}

export interface ChunkDetail {
  index: number;
  size: number;
  hash: string;
  id: string;
  enc?: string;
}

export interface FileInfoResponse {
  name: string;
  path: string;
  size: number;
  modTime: string;
  encrypted: boolean;
  chunks: ChunkDetail[];
}

export type ViewMode = 'list' | 'grid';
export type NavSection = 'files' | 'encrypted' | 'status';
export type SortField = 'name' | 'size' | 'modTime';
export type SortDirection = 'asc' | 'desc';
