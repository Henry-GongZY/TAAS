import DescriptionOutlinedIcon from '@mui/icons-material/DescriptionOutlined';
import FolderIcon from '@mui/icons-material/Folder';
import ImageOutlinedIcon from '@mui/icons-material/ImageOutlined';
import VideoFileOutlinedIcon from '@mui/icons-material/VideoFileOutlined';
import AudioFileOutlinedIcon from '@mui/icons-material/AudioFileOutlined';
import FolderZipOutlinedIcon from '@mui/icons-material/FolderZipOutlined';
import CodeOutlinedIcon from '@mui/icons-material/CodeOutlined';
import { getFileCategory } from '../utils/format';

interface FileIconProps {
  name: string;
  isDir: boolean;
  size?: 'small' | 'medium' | 'large';
}

export function FileIcon({ name, isDir, size = 'medium' }: FileIconProps) {
  const category = getFileCategory(name, isDir);
  const fontSize = size === 'large' ? 40 : size === 'small' ? 20 : 24;

  switch (category) {
    case 'folder':
      return <FolderIcon sx={{ fontSize, color: '#5F6368' }} />;
    case 'image':
      return <ImageOutlinedIcon sx={{ fontSize, color: '#D93025' }} />;
    case 'video':
      return <VideoFileOutlinedIcon sx={{ fontSize, color: '#E37400' }} />;
    case 'audio':
      return <AudioFileOutlinedIcon sx={{ fontSize, color: '#188038' }} />;
    case 'archive':
      return <FolderZipOutlinedIcon sx={{ fontSize, color: '#8430CE' }} />;
    case 'code':
      return <CodeOutlinedIcon sx={{ fontSize, color: '#0B57D0' }} />;
    default:
      return <DescriptionOutlinedIcon sx={{ fontSize, color: '#1967D2' }} />;
  }
}
