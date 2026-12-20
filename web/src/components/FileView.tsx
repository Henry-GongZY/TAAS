import {
  Box,
  Card,
  CardActionArea,
  Chip,
  IconButton,
  Paper,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TableSortLabel,
  Tooltip,
  Typography,
} from '@mui/material';
import DownloadOutlinedIcon from '@mui/icons-material/DownloadOutlined';
import DriveFileRenameOutlineIcon from '@mui/icons-material/DriveFileRenameOutline';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import InfoOutlinedIcon from '@mui/icons-material/InfoOutlined';
import LockOutlinedIcon from '@mui/icons-material/LockOutlined';
import FolderOpenOutlinedIcon from '@mui/icons-material/FolderOpenOutlined';
import type { FileEntry, SortDirection, SortField, ViewMode } from '../types/api';
import { formatBytes, formatDate } from '../utils/format';
import { FileIcon } from './FileIcon';

interface FileViewProps {
  entries: FileEntry[];
  viewMode: ViewMode;
  sortField: SortField;
  sortDir: SortDirection;
  onSort: (field: SortField) => void;
  onOpenEntry: (entry: FileEntry) => void;
  onInspect: (entry: FileEntry) => void;
  onDownload: (entry: FileEntry) => void;
  onRename: (entry: FileEntry) => void;
  onDelete: (entry: FileEntry) => void;
  emptyText?: string;
}

export function FileView({
  entries,
  viewMode,
  sortField,
  sortDir,
  onSort,
  onOpenEntry,
  onInspect,
  onDownload,
  onRename,
  onDelete,
  emptyText = '当前目录为空',
}: FileViewProps) {
  if (entries.length === 0) {
    return (
      <Box
        sx={{
          py: 10,
          px: 2,
          textAlign: 'center',
          color: 'text.secondary',
        }}
      >
        <FolderOpenOutlinedIcon sx={{ fontSize: 56, opacity: 0.45, mb: 1.5 }} />
        <Typography variant="subtitle1" color="text.secondary">
          {emptyText}
        </Typography>
        <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
          点击左侧「上传文件」或将文件拖拽到此区域即可上传
        </Typography>
      </Box>
    );
  }

  if (viewMode === 'grid') {
    return (
      <Box
        sx={{
          display: 'grid',
          gridTemplateColumns: {
            xs: 'repeat(auto-fill, minmax(156px, 1fr))',
            sm: 'repeat(auto-fill, minmax(196px, 1fr))',
          },
          gap: 2,
          p: 2,
        }}
      >
        {entries.map((entry) => (
          <Card
            key={entry.path}
            variant="outlined"
            sx={{
              borderRadius: 4,
              borderColor: 'divider',
              transition: 'border-color 0.15s, box-shadow 0.15s',
              '&:hover': {
                borderColor: 'primary.main',
                boxShadow: (theme) =>
                  theme.palette.mode === 'light'
                    ? '0 4px 12px rgba(11,87,208,0.1)'
                    : '0 4px 12px rgba(0,0,0,0.45)',
              },
            }}
          >
            <CardActionArea
              onClick={() => (entry.isDir ? onOpenEntry(entry) : onInspect(entry))}
              sx={{ p: 2, height: '100%' }}
            >
              <Stack spacing={1.5} alignItems="center" sx={{ py: 1 }}>
                <FileIcon name={entry.name} isDir={entry.isDir} size="large" />
                <Box sx={{ width: '100%', textAlign: 'center' }}>
                  <Typography variant="body2" fontWeight={600} noWrap>
                    {entry.name}
                  </Typography>
                  <Typography variant="caption" color="text.secondary">
                    {entry.isDir
                      ? '文件夹'
                      : `${formatBytes(entry.size)} · ${entry.chunkCount} 片`}
                  </Typography>
                </Box>
                {entry.encrypted && (
                  <Chip
                    icon={<LockOutlinedIcon sx={{ fontSize: 13 }} />}
                    label="已加密"
                    size="small"
                    color="success"
                    variant="outlined"
                    sx={{ height: 22, fontSize: 11 }}
                  />
                )}
              </Stack>
            </CardActionArea>
          </Card>
        ))}
      </Box>
    );
  }

  return (
    <TableContainer component={Paper} sx={{ borderRadius: 3 }}>
      <Table size="medium" aria-label="文件列表">
        <TableHead>
          <TableRow>
            <TableCell sx={{ fontWeight: 600 }}>
              <TableSortLabel
                active={sortField === 'name'}
                direction={sortField === 'name' ? sortDir : 'asc'}
                onClick={() => onSort('name')}
              >
                名称
              </TableSortLabel>
            </TableCell>
            <TableCell sx={{ fontWeight: 600, display: { xs: 'none', sm: 'table-cell' } }}>
              状态
            </TableCell>
            <TableCell
              align="right"
              sx={{ fontWeight: 600, display: { xs: 'none', sm: 'table-cell' } }}
            >
              <TableSortLabel
                active={sortField === 'size'}
                direction={sortField === 'size' ? sortDir : 'asc'}
                onClick={() => onSort('size')}
              >
                大小
              </TableSortLabel>
            </TableCell>
            <TableCell
              align="right"
              sx={{ fontWeight: 600, display: { xs: 'none', md: 'table-cell' } }}
            >
              <TableSortLabel
                active={sortField === 'modTime'}
                direction={sortField === 'modTime' ? sortDir : 'desc'}
                onClick={() => onSort('modTime')}
              >
                修改时间
              </TableSortLabel>
            </TableCell>
            <TableCell align="right" sx={{ fontWeight: 600, width: 176 }}>
              操作
            </TableCell>
          </TableRow>
        </TableHead>
        <TableBody>
          {entries.map((entry) => (
            <TableRow
              key={entry.path}
              hover
              sx={{
                cursor: 'pointer',
                '&:last-child td': { borderBottom: 0 },
              }}
              onClick={() => (entry.isDir ? onOpenEntry(entry) : onInspect(entry))}
            >
              <TableCell>
                <Stack direction="row" spacing={1.5} alignItems="center">
                  <FileIcon name={entry.name} isDir={entry.isDir} size="small" />
                  <Box sx={{ minWidth: 0 }}>
                    <Typography variant="body2" fontWeight={500} noWrap>
                      {entry.name}
                    </Typography>
                    {!entry.isDir && (
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        sx={{ display: { sm: 'none' } }}
                      >
                        {formatBytes(entry.size)} · {entry.chunkCount} 片
                      </Typography>
                    )}
                  </Box>
                </Stack>
              </TableCell>
              <TableCell sx={{ display: { xs: 'none', sm: 'table-cell' } }}>
                {entry.isDir ? (
                  <Typography variant="caption" color="text.secondary">
                    目录
                  </Typography>
                ) : entry.encrypted ? (
                  <Chip
                    icon={<LockOutlinedIcon sx={{ fontSize: 14 }} />}
                    label={`AES-GCM · ${entry.chunkCount} 片`}
                    size="small"
                    color="success"
                    variant="outlined"
                    sx={{ height: 24, fontSize: 12 }}
                  />
                ) : (
                  <Chip
                    label={`明文 · ${entry.chunkCount} 片`}
                    size="small"
                    variant="outlined"
                    sx={{ height: 24, fontSize: 12 }}
                  />
                )}
              </TableCell>
              <TableCell
                align="right"
                sx={{
                  display: { xs: 'none', sm: 'table-cell' },
                  color: 'text.secondary',
                  fontVariantNumeric: 'tabular-nums',
                }}
              >
                {entry.isDir ? '—' : formatBytes(entry.size)}
              </TableCell>
              <TableCell
                align="right"
                sx={{
                  display: { xs: 'none', md: 'table-cell' },
                  color: 'text.secondary',
                }}
              >
                {entry.isDir ? '—' : formatDate(entry.modTime)}
              </TableCell>
              <TableCell align="right" onClick={(e) => e.stopPropagation()}>
                <Stack direction="row" spacing={0.25} justifyContent="flex-end">
                  {!entry.isDir && (
                    <>
                      <Tooltip title="分片详情">
                        <IconButton
                          size="small"
                          aria-label="分片详情"
                          onClick={() => onInspect(entry)}
                        >
                          <InfoOutlinedIcon fontSize="small" />
                        </IconButton>
                      </Tooltip>
                      <Tooltip title="下载">
                        <IconButton
                          size="small"
                          aria-label="下载"
                          onClick={() => onDownload(entry)}
                        >
                          <DownloadOutlinedIcon fontSize="small" />
                        </IconButton>
                      </Tooltip>
                    </>
                  )}
                  <Tooltip title="重命名 / 移动">
                    <IconButton
                      size="small"
                      aria-label="重命名"
                      onClick={() => onRename(entry)}
                    >
                      <DriveFileRenameOutlineIcon fontSize="small" />
                    </IconButton>
                  </Tooltip>
                  <Tooltip title="删除">
                    <IconButton
                      size="small"
                      aria-label="删除"
                      color="error"
                      onClick={() => onDelete(entry)}
                    >
                      <DeleteOutlineIcon fontSize="small" />
                    </IconButton>
                  </Tooltip>
                </Stack>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </TableContainer>
  );
}
