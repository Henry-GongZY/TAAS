import {
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  Drawer,
  IconButton,
  Paper,
  Stack,
  Typography,
} from '@mui/material';
import CloseIcon from '@mui/icons-material/Close';
import DownloadOutlinedIcon from '@mui/icons-material/DownloadOutlined';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import LockOutlinedIcon from '@mui/icons-material/LockOutlined';
import LockOpenOutlinedIcon from '@mui/icons-material/LockOpenOutlined';
import type { FileInfoResponse } from '../types/api';
import { formatBytes, formatDate } from '../utils/format';
import { FileIcon } from './FileIcon';

interface FileDetailsDrawerProps {
  open: boolean;
  loading: boolean;
  info: FileInfoResponse | null;
  error: string | null;
  onClose: () => void;
  onDownload: (path: string) => void;
  onDelete: (path: string, name: string) => void;
}

export function FileDetailsDrawer({
  open,
  loading,
  info,
  error,
  onClose,
  onDownload,
  onDelete,
}: FileDetailsDrawerProps) {
  return (
    <Drawer
      anchor="right"
      open={open}
      onClose={onClose}
      PaperProps={{
        sx: {
          width: { xs: '100%', sm: 380 },
          bgcolor: 'background.paper',
          p: 2.5,
        },
      }}
    >
      <Stack direction="row" alignItems="center" justifyContent="space-between" sx={{ mb: 2 }}>
        <Typography variant="h6">文件与分片详情</Typography>
        <IconButton aria-label="关闭详情" onClick={onClose} size="small">
          <CloseIcon />
        </IconButton>
      </Stack>

      <Divider sx={{ mb: 2.5 }} />

      {loading && (
        <Box sx={{ display: 'grid', placeItems: 'center', py: 8 }}>
          <CircularProgress size={32} />
        </Box>
      )}

      {!loading && error && (
        <Typography color="error" variant="body2">
          {error}
        </Typography>
      )}

      {!loading && !error && info && (
        <Stack spacing={2.5} sx={{ flex: 1, minHeight: 0 }}>
          <Stack direction="row" spacing={1.5} alignItems="center">
            <FileIcon name={info.name} isDir={false} size="large" />
            <Box sx={{ minWidth: 0 }}>
              <Typography variant="subtitle1" noWrap title={info.name}>
                {info.name}
              </Typography>
              <Typography variant="caption" color="text.secondary" noWrap display="block">
                /{info.path}
              </Typography>
            </Box>
          </Stack>

          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
            <Chip
              icon={info.encrypted ? <LockOutlinedIcon /> : <LockOpenOutlinedIcon />}
              label={info.encrypted ? 'AES-256-GCM 加密' : '明文存储'}
              color={info.encrypted ? 'success' : 'default'}
              size="small"
              variant="outlined"
            />
            <Chip label={`${info.chunks.length} 个分片`} size="small" variant="outlined" />
          </Stack>

          <Paper variant="outlined" sx={{ p: 2, borderRadius: 3 }}>
            <Stack spacing={1.25}>
              <Row label="文件大小" value={formatBytes(info.size)} />
              <Row label="修改时间" value={formatDate(info.modTime)} />
              <Row label="存储路径" value={`/${info.path}`} mono />
            </Stack>
          </Paper>

          <Stack direction="row" spacing={1.5}>
            <Button
              variant="contained"
              startIcon={<DownloadOutlinedIcon />}
              fullWidth
              onClick={() => onDownload(info.path)}
            >
              下载
            </Button>
            <Button
              variant="outlined"
              color="error"
              startIcon={<DeleteOutlineIcon />}
              onClick={() => onDelete(info.path, info.name)}
            >
              删除
            </Button>
          </Stack>

          <Divider />

          <Box sx={{ flex: 1, overflowY: 'auto', pr: 0.5 }}>
            <Typography variant="subtitle2" sx={{ mb: 1.5 }}>
              Telegram 分片映射（{info.chunks.length}）
            </Typography>
            {info.chunks.length === 0 ? (
              <Typography variant="body2" color="text.secondary">
                空文件，无远端分片。
              </Typography>
            ) : (
              <Stack spacing={1.25}>
                {info.chunks.map((ch) => (
                  <Paper
                    key={ch.id}
                    variant="outlined"
                    sx={{ p: 1.5, borderRadius: 2.5 }}
                  >
                    <Stack direction="row" justifyContent="space-between" alignItems="center">
                      <Typography variant="body2" fontWeight={600}>
                        分片 #{ch.index + 1}
                      </Typography>
                      <Typography variant="caption" color="text.secondary">
                        {formatBytes(ch.size)}
                      </Typography>
                    </Stack>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      display="block"
                      noWrap
                      title={ch.hash}
                      sx={{
                        mt: 0.5,
                        fontFamily: '"JetBrains Mono", monospace',
                        fontSize: 11,
                      }}
                    >
                      MD5: {ch.hash}
                    </Typography>
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      display="block"
                      noWrap
                      title={ch.id}
                      sx={{
                        fontFamily: '"JetBrains Mono", monospace',
                        fontSize: 11,
                      }}
                    >
                      ID: {ch.id}
                    </Typography>
                  </Paper>
                ))}
              </Stack>
            )}
          </Box>
        </Stack>
      )}
    </Drawer>
  );
}

function Row({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <Stack direction="row" justifyContent="space-between" spacing={2}>
      <Typography variant="caption" color="text.secondary" sx={{ flexShrink: 0 }}>
        {label}
      </Typography>
      <Typography
        variant="caption"
        sx={{
          fontWeight: 500,
          textAlign: 'right',
          wordBreak: 'break-all',
          fontFamily: mono ? '"JetBrains Mono", monospace' : undefined,
        }}
      >
        {value}
      </Typography>
    </Stack>
  );
}
