import { useEffect, useRef, useState } from 'react';
import {
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  LinearProgress,
  Stack,
  TextField,
  Typography,
} from '@mui/material';
import CloudUploadOutlinedIcon from '@mui/icons-material/CloudUploadOutlined';
import { formatBytes } from '../utils/format';

interface UploadDialogProps {
  open: boolean;
  currentDir: string;
  onClose: () => void;
  onUpload: (files: File[], onProgress: (name: string, pct: number) => void) => Promise<void>;
}

export function UploadDialog({ open, currentDir, onClose, onUpload }: UploadDialogProps) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [selected, setSelected] = useState<File[]>([]);
  const [dragging, setDragging] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [progress, setProgress] = useState<{ name: string; pct: number } | null>(null);

  useEffect(() => {
    if (!open) {
      setSelected([]);
      setProgress(null);
      setUploading(false);
      setDragging(false);
    }
  }, [open]);

  const handleFiles = (list: FileList | null) => {
    if (!list) return;
    setSelected(Array.from(list));
  };

  const handleSubmit = async () => {
    if (selected.length === 0) return;
    setUploading(true);
    try {
      await onUpload(selected, (name, pct) => setProgress({ name, pct }));
      onClose();
    } finally {
      setUploading(false);
    }
  };

  return (
    <Dialog open={open} onClose={uploading ? undefined : onClose} fullWidth maxWidth="sm">
      <DialogTitle>上传文件到 /{currentDir || ''}</DialogTitle>
      <DialogContent>
        <Box
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragging(false);
            handleFiles(e.dataTransfer.files);
          }}
          onClick={() => inputRef.current?.click()}
          sx={{
            mt: 1,
            p: 4,
            borderRadius: 4,
            border: '2px dashed',
            borderColor: dragging ? 'primary.main' : 'divider',
            bgcolor: dragging ? 'action.hover' : 'background.default',
            textAlign: 'center',
            cursor: 'pointer',
            transition: 'border-color 0.15s, background-color 0.15s',
          }}
        >
          <input
            ref={inputRef}
            type="file"
            multiple
            hidden
            onChange={(e) => handleFiles(e.target.files)}
          />
          <CloudUploadOutlinedIcon sx={{ fontSize: 44, color: 'primary.main', mb: 1 }} />
          <Typography variant="subtitle2">
            拖拽文件到此处，或点击选择文件
          </Typography>
          <Typography variant="caption" color="text.secondary" display="block" sx={{ mt: 0.5 }}>
            文件将自动按分片大小切分，并在开启加密时先进行 AES-256-GCM 加密
          </Typography>
        </Box>

        {selected.length > 0 && (
          <Stack spacing={0.75} sx={{ mt: 2 }}>
            <Typography variant="caption" color="text.secondary" fontWeight={600}>
              已选择 {selected.length} 个文件
            </Typography>
            {selected.map((f) => (
              <Stack
                key={`${f.name}-${f.size}`}
                direction="row"
                justifyContent="space-between"
                sx={{ px: 1.5, py: 0.75, borderRadius: 2, bgcolor: 'background.default' }}
              >
                <Typography variant="body2" noWrap sx={{ mr: 2 }}>
                  {f.name}
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ flexShrink: 0 }}>
                  {formatBytes(f.size)}
                </Typography>
              </Stack>
            ))}
          </Stack>
        )}

        {uploading && progress && (
          <Box sx={{ mt: 2.5 }}>
            <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
              <Typography variant="caption" noWrap sx={{ mr: 2 }}>
                正在上传：{progress.name}
              </Typography>
              <Typography variant="caption" fontWeight={600}>
                {progress.pct}%
              </Typography>
            </Stack>
            <LinearProgress
              variant="determinate"
              value={progress.pct}
              sx={{ height: 6, borderRadius: 999 }}
            />
          </Box>
        )}
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2 }}>
        <Button onClick={onClose} disabled={uploading}>
          取消
        </Button>
        <Button
          id="confirm-upload-btn"
          variant="contained"
          onClick={handleSubmit}
          disabled={selected.length === 0 || uploading}
        >
          {uploading ? '上传中...' : '开始上传'}
        </Button>
      </DialogActions>
    </Dialog>
  );
}

interface TextInputDialogProps {
  open: boolean;
  title: string;
  label: string;
  initialValue?: string;
  confirmText: string;
  helperText?: string;
  onClose: () => void;
  onConfirm: (value: string) => Promise<void>;
}

export function TextInputDialog({
  open,
  title,
  label,
  initialValue = '',
  confirmText,
  helperText,
  onClose,
  onConfirm,
}: TextInputDialogProps) {
  const [value, setValue] = useState(initialValue);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (open) {
      setValue(initialValue);
      setBusy(false);
    }
  }, [open, initialValue]);

  const submit = async () => {
    const trimmed = value.trim();
    if (!trimmed) return;
    setBusy(true);
    try {
      await onConfirm(trimmed);
      onClose();
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onClose={busy ? undefined : onClose} fullWidth maxWidth="xs">
      <DialogTitle>{title}</DialogTitle>
      <DialogContent>
        <TextField
          autoFocus
          margin="dense"
          label={label}
          fullWidth
          value={value}
          helperText={helperText}
          onChange={(e) => setValue(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              void submit();
            }
          }}
        />
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2 }}>
        <Button onClick={onClose} disabled={busy}>
          取消
        </Button>
        <Button variant="contained" onClick={submit} disabled={!value.trim() || busy}>
          {confirmText}
        </Button>
      </DialogActions>
    </Dialog>
  );
}

interface ConfirmDeleteDialogProps {
  open: boolean;
  targetName: string;
  isDir: boolean;
  onClose: () => void;
  onConfirm: () => Promise<void>;
}

export function ConfirmDeleteDialog({
  open,
  targetName,
  isDir,
  onClose,
  onConfirm,
}: ConfirmDeleteDialogProps) {
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    setBusy(true);
    try {
      await onConfirm();
      onClose();
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onClose={busy ? undefined : onClose} fullWidth maxWidth="xs">
      <DialogTitle>确认删除{isDir ? '文件夹' : '文件'}？</DialogTitle>
      <DialogContent>
        <Typography variant="body2" color="text.secondary">
          将删除 <strong>{targetName}</strong>
          {isDir ? '（仅支持删除空文件夹）' : '，并同步清理 Telegram 上对应的分片消息。'}
        </Typography>
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2 }}>
        <Button onClick={onClose} disabled={busy}>
          取消
        </Button>
        <Button variant="contained" color="error" onClick={submit} disabled={busy}>
          {busy ? '删除中...' : '删除'}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
