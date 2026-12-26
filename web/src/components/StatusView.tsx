import {
  Alert,
  Box,
  Chip,
  Divider,
  Paper,
  Stack,
  Typography,
} from '@mui/material';
import LockOutlinedIcon from '@mui/icons-material/LockOutlined';
import LockOpenOutlinedIcon from '@mui/icons-material/LockOpenOutlined';
import KeyOutlinedIcon from '@mui/icons-material/KeyOutlined';
import LayersOutlinedIcon from '@mui/icons-material/LayersOutlined';
import FolderOutlinedIcon from '@mui/icons-material/FolderOutlined';
import DataUsageOutlinedIcon from '@mui/icons-material/DataUsageOutlined';
import type { StatusResponse } from '../types/api';
import { formatBytes } from '../utils/format';

interface StatusViewProps {
  status: StatusResponse | null;
}

export function StatusView({ status }: StatusViewProps) {
  if (!status) {
    return (
      <Typography color="text.secondary" sx={{ p: 3 }}>
        正在加载存储状态...
      </Typography>
    );
  }

  return (
    <Stack spacing={3} sx={{ p: { xs: 2, sm: 3 }, maxWidth: 960 }}>
      <Box>
        <Typography variant="h5">存储与安全</Typography>
        <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
          查看当前 Telegram 分片存储的容量统计与客户端加密配置状态。
        </Typography>
      </Box>

      {status.demo && (
        <Alert severity="info" variant="outlined" sx={{ borderRadius: 3 }}>
          当前运行在<strong>演示模式</strong>（内存 Mock 存储）。正式使用时可配置 Bot API（
          <code>TAAS_TG_TOKEN</code> 与 <code>TAAS_TG_CHAT_ID</code>）或 MTProto 会话（
          <code>TAAS_TG_SESSION</code>）并运行 <code>taas serve</code>。
        </Alert>
      )}

      <Box
        sx={{
          display: 'grid',
          gridTemplateColumns: { xs: '1fr', sm: 'repeat(2, 1fr)', md: 'repeat(4, 1fr)' },
          gap: 2,
        }}
      >
        <MetricCard
          icon={<FolderOutlinedIcon color="primary" />}
          label="文件总数"
          value={`${status.fileCount}`}
        />
        <MetricCard
          icon={<DataUsageOutlinedIcon color="primary" />}
          label="总大小"
          value={formatBytes(status.totalSize)}
        />
        <MetricCard
          icon={<LayersOutlinedIcon color="primary" />}
          label="远端分片数"
          value={`${status.chunkCount}`}
        />
        <MetricCard
          icon={<LockOutlinedIcon color="success" />}
          label="已加密文件"
          value={`${status.encryptedFiles}`}
        />
      </Box>

      <Paper variant="outlined" sx={{ p: 3, borderRadius: 4 }}>
        <Typography variant="subtitle1" sx={{ mb: 2 }}>
          客户端加密配置
        </Typography>
        <Stack spacing={2}>
          <Stack direction="row" justifyContent="space-between" alignItems="center">
            <Box>
              <Typography variant="body2" fontWeight={600}>
                当前存储后端
              </Typography>
              <Typography variant="caption" color="text.secondary">
                {status.chatId ? `目标会话：${status.chatId}` : '未指定目标会话'}
              </Typography>
            </Box>
            <Chip
              label={
                status.backend === 'mtproto'
                  ? 'MTProto (.session)'
                  : status.backend === 'bot-api'
                    ? 'Bot API'
                    : status.demo
                      ? 'Demo (内存)'
                      : status.backend || '未知'
              }
              color={status.backend === 'mtproto' ? 'primary' : status.demo ? 'default' : 'info'}
              variant="outlined"
            />
          </Stack>

          <Divider />

          <Stack direction="row" justifyContent="space-between" alignItems="center">
            <Box>
              <Typography variant="body2" fontWeight={600}>
                新上传文件加密
              </Typography>
              <Typography variant="caption" color="text.secondary">
                通过 ~/.taas/config.json、TAAS_ENCRYPT 或 --encrypt 控制
              </Typography>
            </Box>
            <Chip
              icon={status.encryptNew ? <LockOutlinedIcon /> : <LockOpenOutlinedIcon />}
              label={status.encryptNew ? '已开启 AES-256-GCM' : '未开启（明文）'}
              color={status.encryptNew ? 'success' : 'default'}
              variant="outlined"
            />
          </Stack>

          <Divider />

          <Stack direction="row" justifyContent="space-between" alignItems="center">
            <Box>
              <Typography variant="body2" fontWeight={600}>
                解密密钥状态
              </Typography>
              <Typography variant="caption" color="text.secondary">
                密钥仅保存在本地，后端 API 不会暴露任何密钥内容
              </Typography>
            </Box>
            <Chip
              icon={<KeyOutlinedIcon />}
              label={status.hasKey ? '已加载密钥' : '未加载'}
              color={status.hasKey ? 'primary' : 'default'}
              variant="outlined"
            />
          </Stack>

          <Divider />

          <Stack direction="row" justifyContent="space-between" alignItems="center">
            <Box>
              <Typography variant="body2" fontWeight={600}>
                单分片上限
              </Typography>
              <Typography variant="caption" color="text.secondary">
                {status.backend === 'mtproto'
                  ? 'MTProto 用户账号支持大文件分片（普通账号 2 GB，默认 19 MB 以提升并发与稳定性）'
                  : '标准 Telegram Bot API 下载上限为 20 MB，默认设为 19 MB 留出余量'}
              </Typography>
            </Box>
            <Typography variant="body2" fontWeight={600}>
              {formatBytes(status.chunkSize)}
            </Typography>
          </Stack>
        </Stack>
      </Paper>

      <Paper variant="outlined" sx={{ p: 3, borderRadius: 4 }}>
        <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
          CLI 常用命令
        </Typography>
        <Box
          component="pre"
          sx={{
            m: 0,
            p: 2,
            borderRadius: 2.5,
            bgcolor: 'background.default',
            fontFamily: '"JetBrains Mono", monospace',
            fontSize: 12.5,
            overflowX: 'auto',
            lineHeight: 1.7,
          }}
        >
          {`# 验证 MTProto 登录状态与查看可用群组/频道 ID
taas whoami
taas chats

# 生成本地加密密钥（请妥善备份）
taas keygen

# 挂载为本地读写目录（需要 fuse3）
taas mount ~/telegram

# 启动 Web 控制台（仅监听本地回环地址）
taas serve --addr 127.0.0.1:8080`}
        </Box>
      </Paper>
    </Stack>
  );
}

function MetricCard({
  icon,
  label,
  value,
}: {
  icon: React.ReactNode;
  label: string;
  value: string;
}) {
  return (
    <Paper variant="outlined" sx={{ p: 2.5, borderRadius: 4 }}>
      <Stack spacing={1}>
        <Box>{icon}</Box>
        <Typography variant="caption" color="text.secondary">
          {label}
        </Typography>
        <Typography variant="h5">{value}</Typography>
      </Stack>
    </Paper>
  );
}
