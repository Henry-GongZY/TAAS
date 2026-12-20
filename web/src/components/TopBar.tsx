import {
  AppBar,
  Box,
  Chip,
  IconButton,
  InputAdornment,
  Stack,
  TextField,
  Toolbar,
  Tooltip,
} from '@mui/material';
import SearchIcon from '@mui/icons-material/Search';
import ClearIcon from '@mui/icons-material/Clear';
import MenuIcon from '@mui/icons-material/Menu';
import RefreshIcon from '@mui/icons-material/Refresh';
import DarkModeOutlinedIcon from '@mui/icons-material/DarkModeOutlined';
import LightModeOutlinedIcon from '@mui/icons-material/LightModeOutlined';
import type { StatusResponse } from '../types/api';

interface TopBarProps {
  query: string;
  onQueryChange: (q: string) => void;
  onRefresh: () => void;
  onOpenMobileMenu: () => void;
  mode: 'light' | 'dark';
  onToggleMode: () => void;
  status: StatusResponse | null;
}

export function TopBar({
  query,
  onQueryChange,
  onRefresh,
  onOpenMobileMenu,
  mode,
  onToggleMode,
  status,
}: TopBarProps) {
  return (
    <AppBar
      position="sticky"
      color="transparent"
      elevation={0}
      sx={{
        bgcolor: 'background.default',
        pt: 1,
        pb: 0.5,
      }}
    >
      <Toolbar sx={{ gap: 1.5, minHeight: { xs: 56, sm: 64 } }}>
        <IconButton
          id="mobile-menu-btn"
          aria-label="打开导航菜单"
          onClick={onOpenMobileMenu}
          sx={{ display: { md: 'none' } }}
        >
          <MenuIcon />
        </IconButton>

        <TextField
          id="search-input"
          value={query}
          onChange={(e) => onQueryChange(e.target.value)}
          placeholder="搜索当前目录中的文件或文件夹..."
          size="small"
          fullWidth
          sx={{
            maxWidth: 640,
            '& .MuiOutlinedInput-root': {
              borderRadius: 999,
              bgcolor: (theme) =>
                theme.palette.mode === 'light' ? '#E9EEF6' : '#282A2C',
              '& fieldset': { borderColor: 'transparent' },
              '&:hover fieldset': { borderColor: 'transparent' },
              '&.Mui-focused': {
                bgcolor: 'background.paper',
                boxShadow: (theme) =>
                  theme.palette.mode === 'light'
                    ? '0 1px 6px rgba(32,33,36,0.18)'
                    : '0 1px 6px rgba(0,0,0,0.55)',
              },
              '&.Mui-focused fieldset': { borderColor: 'transparent' },
            },
          }}
          slotProps={{
            input: {
              startAdornment: (
                <InputAdornment position="start">
                  <SearchIcon fontSize="small" color="action" />
                </InputAdornment>
              ),
              endAdornment: query ? (
                <InputAdornment position="end">
                  <IconButton
                    size="small"
                    aria-label="清除搜索"
                    onClick={() => onQueryChange('')}
                  >
                    <ClearIcon fontSize="small" />
                  </IconButton>
                </InputAdornment>
              ) : null,
            },
          }}
        />

        <Box sx={{ flex: 1 }} />

        <Stack direction="row" spacing={1} alignItems="center">
          {status?.demo && (
            <Chip
              label="演示模式"
              size="small"
              color="warning"
              variant="outlined"
              sx={{ display: { xs: 'none', sm: 'inline-flex' } }}
            />
          )}
          <Tooltip title="刷新列表">
            <IconButton id="refresh-btn" aria-label="刷新列表" onClick={onRefresh}>
              <RefreshIcon />
            </IconButton>
          </Tooltip>
          <Tooltip title={mode === 'light' ? '切换深色模式' : '切换浅色模式'}>
            <IconButton
              id="theme-toggle-btn"
              aria-label="切换主题"
              onClick={onToggleMode}
            >
              {mode === 'light' ? <DarkModeOutlinedIcon /> : <LightModeOutlinedIcon />}
            </IconButton>
          </Tooltip>
        </Stack>
      </Toolbar>
    </AppBar>
  );
}
