import {
  Box,
  Button,
  Divider,
  Drawer,
  LinearProgress,
  List,
  ListItemButton,
  ListItemIcon,
  ListItemText,
  Stack,
  Typography,
} from '@mui/material';
import AddIcon from '@mui/icons-material/Add';
import FolderOutlinedIcon from '@mui/icons-material/FolderOutlined';
import LockOutlinedIcon from '@mui/icons-material/LockOutlined';
import StorageOutlinedIcon from '@mui/icons-material/StorageOutlined';
import CloudDoneOutlinedIcon from '@mui/icons-material/CloudDoneOutlined';
import type { NavSection, StatusResponse } from '../types/api';
import { formatBytes } from '../utils/format';

export const DRAWER_WIDTH = 260;

interface SidebarProps {
  section: NavSection;
  onSelectSection: (section: NavSection) => void;
  onOpenUpload: () => void;
  status: StatusResponse | null;
  mobileOpen: boolean;
  onCloseMobile: () => void;
}

const navItems: { id: NavSection; label: string; icon: React.ReactNode }[] = [
  { id: 'files', label: '全部文件', icon: <FolderOutlinedIcon /> },
  { id: 'encrypted', label: '已加密文件', icon: <LockOutlinedIcon /> },
  { id: 'status', label: '存储与安全', icon: <StorageOutlinedIcon /> },
];

export function Sidebar({
  section,
  onSelectSection,
  onOpenUpload,
  status,
  mobileOpen,
  onCloseMobile,
}: SidebarProps) {
  const encryptedRatio =
    status && status.fileCount > 0
      ? Math.round((status.encryptedFiles / status.fileCount) * 100)
      : 0;

  const content = (
    <Box
      sx={{
        display: 'flex',
        flexDirection: 'column',
        height: '100%',
        px: 2,
        py: 2,
      }}
    >
      {/* Brand header */}
      <Stack direction="row" spacing={1.5} alignItems="center" sx={{ px: 1, mb: 2.5 }}>
        <Box
          sx={{
            width: 36,
            height: 36,
            borderRadius: 2.5,
            bgcolor: 'primary.main',
            color: 'primary.contrastText',
            display: 'grid',
            placeItems: 'center',
            flexShrink: 0,
          }}
        >
          <CloudDoneOutlinedIcon fontSize="small" />
        </Box>
        <Box sx={{ minWidth: 0 }}>
          <Typography variant="subtitle1" sx={{ lineHeight: 1.15 }}>
            TAAS
          </Typography>
          <Typography variant="caption" color="text.secondary" noWrap>
            Telegram 本地存储
          </Typography>
        </Box>
      </Stack>

      {/* Primary FAB-style upload button */}
      <Button
        id="sidebar-upload-btn"
        variant="contained"
        startIcon={<AddIcon />}
        onClick={() => {
          onOpenUpload();
          onCloseMobile();
        }}
        sx={{
          justifyContent: 'flex-start',
          py: 1.4,
          px: 2.5,
          borderRadius: 4,
          mb: 2.5,
          bgcolor: 'background.paper',
          color: 'text.primary',
          border: '1px solid',
          borderColor: 'divider',
          boxShadow: (theme) =>
            theme.palette.mode === 'light'
              ? '0 1px 3px rgba(0,0,0,0.08), 0 1px 2px rgba(0,0,0,0.04)'
              : '0 1px 4px rgba(0,0,0,0.4)',
          '&:hover': {
            bgcolor: 'action.hover',
            boxShadow: (theme) =>
              theme.palette.mode === 'light'
                ? '0 3px 8px rgba(0,0,0,0.12)'
                : '0 3px 8px rgba(0,0,0,0.5)',
          },
        }}
      >
        上传文件
      </Button>

      {/* Navigation */}
      <List component="nav" disablePadding>
        {navItems.map((item) => {
          const selected = section === item.id;
          return (
            <ListItemButton
              key={item.id}
              id={`nav-${item.id}`}
              selected={selected}
              onClick={() => {
                onSelectSection(item.id);
                onCloseMobile();
              }}
              sx={{
                px: 2,
                py: 1,
                color: selected ? 'primary.dark' : 'text.primary',
                '&.Mui-selected': {
                  bgcolor: 'action.selected',
                },
                '&.Mui-selected:hover': {
                  bgcolor: 'action.selected',
                },
              }}
            >
              <ListItemIcon
                sx={{
                  minWidth: 36,
                  color: selected ? 'primary.main' : 'text.secondary',
                }}
              >
                {item.icon}
              </ListItemIcon>
              <ListItemText
                primary={item.label}
                primaryTypographyProps={{
                  fontSize: 14,
                  fontWeight: selected ? 600 : 500,
                }}
              />
            </ListItemButton>
          );
        })}
      </List>

      <Box sx={{ flex: 1 }} />

      <Divider sx={{ my: 2 }} />

      {/* Storage summary */}
      <Box sx={{ px: 1 }}>
        <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600 }}>
          存储概览
        </Typography>
        <Typography variant="body2" sx={{ mt: 0.5, fontWeight: 600 }}>
          {status ? formatBytes(status.totalSize) : '—'}
        </Typography>
        <Typography variant="caption" color="text.secondary" display="block">
          {status ? `${status.fileCount} 个文件 · ${status.chunkCount} 个分片` : '加载中...'}
        </Typography>

        <Box sx={{ mt: 1.5 }}>
          <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
            <Typography variant="caption" color="text.secondary">
              加密覆盖率
            </Typography>
            <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600 }}>
              {encryptedRatio}%
            </Typography>
          </Stack>
          <LinearProgress
            variant="determinate"
            value={encryptedRatio}
            sx={{
              height: 6,
              borderRadius: 999,
              bgcolor: 'divider',
            }}
          />
        </Box>
      </Box>
    </Box>
  );

  return (
    <>
      {/* Mobile temporary drawer */}
      <Drawer
        variant="temporary"
        open={mobileOpen}
        onClose={onCloseMobile}
        ModalProps={{ keepMounted: true }}
        sx={{
          display: { xs: 'block', md: 'none' },
          '& .MuiDrawer-paper': {
            width: DRAWER_WIDTH,
            bgcolor: 'background.default',
            borderRight: '1px solid',
            borderColor: 'divider',
          },
        }}
      >
        {content}
      </Drawer>

      {/* Desktop permanent drawer */}
      <Drawer
        variant="permanent"
        open
        sx={{
          display: { xs: 'none', md: 'block' },
          width: DRAWER_WIDTH,
          flexShrink: 0,
          '& .MuiDrawer-paper': {
            width: DRAWER_WIDTH,
            boxSizing: 'border-box',
            bgcolor: 'background.default',
            borderRight: 'none',
          },
        }}
      >
        {content}
      </Drawer>
    </>
  );
}
