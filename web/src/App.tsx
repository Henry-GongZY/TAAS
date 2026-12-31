import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Box,
  Breadcrumbs,
  Button,
  CircularProgress,
  CssBaseline,
  Link,
  Paper,
  Snackbar,
  Stack,
  ThemeProvider,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from '@mui/material';
import CreateNewFolderOutlinedIcon from '@mui/icons-material/CreateNewFolderOutlined';
import UploadFileOutlinedIcon from '@mui/icons-material/UploadFileOutlined';
import ViewListIcon from '@mui/icons-material/ViewList';
import GridViewIcon from '@mui/icons-material/GridView';
import NavigateNextIcon from '@mui/icons-material/NavigateNext';
import { buildTheme } from './theme/theme';
import { api } from './api/client';
import type {
  FileEntry,
  FileInfoResponse,
  NavSection,
  SortDirection,
  SortField,
  StatusResponse,
  ViewMode,
} from './types/api';
import { joinPath, parentPath } from './utils/format';
import { Sidebar } from './components/Sidebar';
import { TopBar } from './components/TopBar';
import { FileView } from './components/FileView';
import { FileDetailsDrawer } from './components/FileDetailsDrawer';
import {
  ConfirmDeleteDialog,
  TextInputDialog,
  UploadDialog,
} from './components/Dialogs';
import { StatusView } from './components/StatusView';

export function App() {
  const [mode, setMode] = useState<'light' | 'dark'>(() => {
    const saved = localStorage.getItem('taas-theme');
    return saved === 'dark' ? 'dark' : 'light';
  });
  const theme = useMemo(() => buildTheme(mode), [mode]);

  const [section, setSection] = useState<NavSection>('files');
  const [currentDir, setCurrentDir] = useState('');
  const activeDir = useRef('');
  const listRequest = useRef(0);
  const detailRequest = useRef(0);
  const navigate = (dir: string) => {
    if (activeDir.current === dir) return;
    activeDir.current = dir;
    ++listRequest.current;
    setEntries([]);
    setCurrentDir(dir);
  };
  const [entries, setEntries] = useState<FileEntry[]>([]);
  const [status, setStatus] = useState<StatusResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [query, setQuery] = useState('');
  const [viewMode, setViewMode] = useState<ViewMode>('list');
  const [sortField, setSortField] = useState<SortField>('name');
  const [sortDir, setSortDir] = useState<SortDirection>('asc');
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);

  // Dialogs & drawer
  const [uploadOpen, setUploadOpen] = useState(false);
  const [mkdirOpen, setMkdirOpen] = useState(false);
  const [renameTarget, setRenameTarget] = useState<FileEntry | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<{ path: string; name: string; isDir: boolean } | null>(null);
  const [detailOpen, setDetailOpen] = useState(false);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailInfo, setDetailInfo] = useState<FileInfoResponse | null>(null);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);

  // Snackbar
  const [toast, setToast] = useState<{ message: string; severity: 'success' | 'error' } | null>(null);

  const notify = useCallback((message: string, severity: 'success' | 'error' = 'success') => {
    setToast({ message, severity });
  }, []);

  const refresh = useCallback(async (dir = currentDir) => {
    // A completed upload may still reference a previously visited directory.
    if (dir !== activeDir.current) return;
    const request = ++listRequest.current;
    setLoading(true);
    try {
      const [statusRes, listRes] = await Promise.all([api.getStatus(), api.listFiles(dir)]);
      if (request !== listRequest.current) return;
      setStatus(statusRes);
      setEntries(listRes.entries);
    } catch (err) {
      if (request !== listRequest.current) return;
      notify(err instanceof Error ? err.message : '加载失败', 'error');
    } finally {
      if (request === listRequest.current) setLoading(false);
    }
  }, [currentDir, notify]);

  useEffect(() => {
    void refresh(currentDir);
  }, [currentDir, refresh]);

  const toggleMode = () => {
    setMode((prev) => {
      const next = prev === 'light' ? 'dark' : 'light';
      localStorage.setItem('taas-theme', next);
      return next;
    });
  };

  const handleSort = (field: SortField) => {
    if (sortField === field) {
      setSortDir((prev) => (prev === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortField(field);
      setSortDir(field === 'modTime' ? 'desc' : 'asc');
    }
  };

  const visibleEntries = useMemo(() => {
    const q = query.trim().toLowerCase();
    let list = entries.filter((e) => {
      if (section === 'encrypted' && !e.isDir && !e.encrypted) return false;
      if (q && !e.name.toLowerCase().includes(q)) return false;
      return true;
    });
    list = [...list].sort((a, b) => {
      if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
      let cmp = 0;
      if (sortField === 'name') {
        cmp = a.name.localeCompare(b.name, 'zh-CN');
      } else if (sortField === 'size') {
        cmp = a.size - b.size;
      } else {
        cmp = (a.modTime || '').localeCompare(b.modTime || '');
      }
      return sortDir === 'asc' ? cmp : -cmp;
    });
    return list;
  }, [entries, query, section, sortField, sortDir]);

  const breadcrumbs = useMemo(() => {
    if (!currentDir) return [];
    const parts = currentDir.split('/').filter(Boolean);
    return parts.map((label, idx) => ({
      label,
      path: parts.slice(0, idx + 1).join('/'),
    }));
  }, [currentDir]);

  const handleInspect = async (entry: FileEntry) => {
    const request = ++detailRequest.current;
    setDetailOpen(true);
    setDetailLoading(true);
    setDetailError(null);
    setDetailInfo(null);
    try {
      const info = await api.getFileInfo(entry.path);
      if (request === detailRequest.current) setDetailInfo(info);
    } catch (err) {
      if (request === detailRequest.current) setDetailError(err instanceof Error ? err.message : '无法读取分片信息');
    } finally {
      if (request === detailRequest.current) setDetailLoading(false);
    }
  };

  const handleDownload = (path: string) => {
    const link = document.createElement('a');
    link.href = api.downloadUrl(path);
    link.click();
  };

  const handleUploadFiles = async (
    files: File[],
    onProgress: (name: string, pct: number) => void,
  ) => {
    try {
      for (const file of files) {
        onProgress(file.name, 0);
        await api.uploadFile(currentDir, file, (pct) => onProgress(file.name, pct));
      }
      notify(`已上传 ${files.length} 个文件`);
    } catch (err) {
      notify(err instanceof Error ? err.message : '上传失败', 'error');
      throw err;
    } finally {
      await refresh(currentDir);
    }
  };

  const handleMkdir = async (name: string) => {
    try {
      await api.createDir(joinPath(currentDir, name));
      notify(`已创建文件夹「${name}」`);
      await refresh(currentDir);
    } catch (err) {
      notify(err instanceof Error ? err.message : '创建失败', 'error');
      throw err;
    }
  };

  const handleRename = async (newName: string) => {
    if (!renameTarget) return;
    const to = newName.includes('/') ? newName : joinPath(parentPath(renameTarget.path), newName);
    try {
      await api.rename(renameTarget.path, to);
      notify(`已重命名为「${newName}」`);
      if (detailInfo?.path === renameTarget.path) {
        setDetailOpen(false);
      }
      await refresh(currentDir);
    } catch (err) {
      notify(err instanceof Error ? err.message : '重命名失败', 'error');
      throw err;
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    try {
      await api.deleteEntry(deleteTarget.path);
      notify(`已删除「${deleteTarget.name}」`);
      if (detailInfo?.path === deleteTarget.path) {
        setDetailOpen(false);
      }
      await refresh(currentDir);
    } catch (err) {
      notify(err instanceof Error ? err.message : '删除失败', 'error');
      throw err;
    }
  };

  const handlePageDrop = async (e: React.DragEvent) => {
    e.preventDefault();
    setDragOver(false);
    if (section === 'status') return;
    const files = Array.from(e.dataTransfer.files);
    if (files.length === 0) return;
    try {
      for (const f of files) {
        await api.uploadFile(currentDir, f);
      }
      notify(`已上传 ${files.length} 个文件`);
    } catch (err) {
      notify(err instanceof Error ? err.message : '上传失败', 'error');
    } finally {
      await refresh(currentDir);
    }
  };

  return (
    <ThemeProvider theme={theme}>
      <CssBaseline />
      <Box sx={{ display: 'flex', minHeight: '100vh', bgcolor: 'background.default' }}>
        <Sidebar
          section={section}
          onSelectSection={(next) => {
            setSection(next);
            if (next !== 'status') {
              void refresh(currentDir);
            }
          }}
          onOpenUpload={() => setUploadOpen(true)}
          status={status}
          mobileOpen={mobileMenuOpen}
          onCloseMobile={() => setMobileMenuOpen(false)}
        />

        <Box
          sx={{
            flex: 1,
            display: 'flex',
            flexDirection: 'column',
            minWidth: 0,
          }}
        >
          <TopBar
            query={query}
            onQueryChange={setQuery}
            onRefresh={() => void refresh(currentDir)}
            onOpenMobileMenu={() => setMobileMenuOpen(true)}
            mode={mode}
            onToggleMode={toggleMode}
            status={status}
          />

          <Box
            component="main"
            onDragOver={(e) => {
              if (section !== 'status') {
                e.preventDefault();
                setDragOver(true);
              }
            }}
            onDragLeave={() => setDragOver(false)}
            onDrop={(e) => void handlePageDrop(e)}
            sx={{
              flex: 1,
              px: { xs: 1.5, sm: 2.5 },
              pb: 3,
              pt: 0.5,
              display: 'flex',
              flexDirection: 'column',
            }}
          >
            <Paper
              sx={{
                flex: 1,
                borderRadius: 5,
                bgcolor: 'background.paper',
                border: dragOver ? '2px dashed' : '1px solid',
                borderColor: dragOver ? 'primary.main' : 'divider',
                overflow: 'hidden',
                display: 'flex',
                flexDirection: 'column',
              }}
            >
              {section === 'status' ? (
                <StatusView status={status} />
              ) : (
                <>
                  {/* Toolbar: Breadcrumbs & View Actions */}
                  <Stack
                    direction={{ xs: 'column', sm: 'row' }}
                    spacing={1.5}
                    alignItems={{ xs: 'stretch', sm: 'center' }}
                    justifyContent="space-between"
                    sx={{
                      px: { xs: 2, sm: 2.5 },
                      py: 2,
                      borderBottom: '1px solid',
                      borderColor: 'divider',
                    }}
                  >
                    <Breadcrumbs
                      separator={<NavigateNextIcon fontSize="small" />}
                      aria-label="路径导航"
                    >
                      <Link
                        component="button"
                        underline="hover"
                        color={breadcrumbs.length === 0 ? 'text.primary' : 'text.secondary'}
                        onClick={() => navigate('')}
                        sx={{ fontWeight: 600, fontSize: 18 }}
                      >
                        {section === 'encrypted' ? '已加密文件' : '我的云端存储'}
                      </Link>
                      {breadcrumbs.map((crumb, idx) => {
                        const isLast = idx === breadcrumbs.length - 1;
                        return isLast ? (
                          <Typography
                            key={crumb.path}
                            color="text.primary"
                            sx={{ fontWeight: 600, fontSize: 18 }}
                          >
                            {crumb.label}
                          </Typography>
                        ) : (
                          <Link
                            key={crumb.path}
                            component="button"
                            underline="hover"
                            color="text.secondary"
                            onClick={() => navigate(crumb.path)}
                            sx={{ fontWeight: 500, fontSize: 16 }}
                          >
                            {crumb.label}
                          </Link>
                        );
                      })}
                    </Breadcrumbs>

                    <Stack direction="row" spacing={1} alignItems="center" justifyContent="flex-end">
                      <Button
                        id="new-folder-btn"
                        variant="outlined"
                        size="small"
                        startIcon={<CreateNewFolderOutlinedIcon />}
                        onClick={() => setMkdirOpen(true)}
                      >
                        新建文件夹
                      </Button>
                      <Button
                        id="toolbar-upload-btn"
                        variant="contained"
                        size="small"
                        startIcon={<UploadFileOutlinedIcon />}
                        onClick={() => setUploadOpen(true)}
                        sx={{ display: { xs: 'inline-flex', md: 'none' } }}
                      >
                        上传
                      </Button>
                      <ToggleButtonGroup
                        size="small"
                        exclusive
                        value={viewMode}
                        onChange={(_, val: ViewMode | null) => val && setViewMode(val)}
                        aria-label="视图切换"
                        sx={{
                          '& .MuiToggleButton-root': {
                            borderRadius: 999,
                            px: 1.5,
                          },
                        }}
                      >
                        <ToggleButton value="list" aria-label="列表视图">
                          <ViewListIcon fontSize="small" />
                        </ToggleButton>
                        <ToggleButton value="grid" aria-label="网格视图">
                          <GridViewIcon fontSize="small" />
                        </ToggleButton>
                      </ToggleButtonGroup>
                    </Stack>
                  </Stack>

                  {/* File list / grid */}
                  <Box sx={{ flex: 1, overflowY: 'auto' }}>
                    {loading ? (
                      <Box sx={{ display: 'grid', placeItems: 'center', py: 12 }}>
                        <CircularProgress size={32} />
                      </Box>
                    ) : (
                      <FileView
                        entries={visibleEntries}
                        viewMode={viewMode}
                        sortField={sortField}
                        sortDir={sortDir}
                        onSort={handleSort}
                        onOpenEntry={(entry) => navigate(entry.path)}
                        onInspect={(entry) => void handleInspect(entry)}
                        onDownload={(entry) => handleDownload(entry.path)}
                        onRename={(entry) => setRenameTarget(entry)}
                        onDelete={(entry) =>
                          setDeleteTarget({
                            path: entry.path,
                            name: entry.name,
                            isDir: entry.isDir,
                          })
                        }
                        emptyText={
                          query
                            ? '没有匹配搜索条件的文件'
                            : section === 'encrypted'
                              ? '当前目录没有已加密文件'
                              : '当前目录为空'
                        }
                      />
                    )}
                  </Box>
                </>
              )}
            </Paper>
          </Box>
        </Box>
      </Box>

      {/* Details Side Drawer */}
      <FileDetailsDrawer
        open={detailOpen}
        loading={detailLoading}
        info={detailInfo}
        error={detailError}
        onClose={() => setDetailOpen(false)}
        onDownload={handleDownload}
        onDelete={(path, name) => setDeleteTarget({ path, name, isDir: false })}
      />

      {/* Dialogs */}
      <UploadDialog
        open={uploadOpen}
        currentDir={currentDir}
        onClose={() => setUploadOpen(false)}
        onUpload={handleUploadFiles}
      />

      <TextInputDialog
        open={mkdirOpen}
        title="新建文件夹"
        label="文件夹名称"
        confirmText="创建"
        onClose={() => setMkdirOpen(false)}
        onConfirm={handleMkdir}
      />

      <TextInputDialog
        open={renameTarget !== null}
        title={renameTarget?.isDir ? '重命名 / 移动文件夹' : '重命名 / 移动文件'}
        label="新名称或目标路径"
        initialValue={renameTarget?.name ?? ''}
        helperText="输入包含 / 的路径可直接移动到其他目录"
        confirmText="保存"
        onClose={() => setRenameTarget(null)}
        onConfirm={handleRename}
      />

      <ConfirmDeleteDialog
        open={deleteTarget !== null}
        targetName={deleteTarget?.name ?? ''}
        isDir={deleteTarget?.isDir ?? false}
        onClose={() => setDeleteTarget(null)}
        onConfirm={handleDelete}
      />

      <Snackbar
        open={toast !== null}
        autoHideDuration={3500}
        onClose={() => setToast(null)}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'center' }}
      >
        <Alert
          onClose={() => setToast(null)}
          severity={toast?.severity ?? 'success'}
          variant="filled"
          sx={{ borderRadius: 999 }}
        >
          {toast?.message}
        </Alert>
      </Snackbar>
    </ThemeProvider>
  );
}
