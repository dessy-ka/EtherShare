import React from 'react';
import {
  Archive,
  AppWindow,
  File,
  FileAudio,
  FileCode2,
  FileImage,
  FileSpreadsheet,
  FileText,
  FileVideo,
  Folder,
  Globe2,
  Palette,
  Presentation,
  type LucideIcon,
} from 'lucide-react';

interface FileTypeIconProps {
  name: string;
  isDirectory?: boolean;
  size?: number;
}

const iconByExtension: Record<string, LucideIcon> = {
  pdf: FileText,
  doc: FileText,
  docx: FileText,
  txt: FileText,
  rtf: FileText,
  xls: FileSpreadsheet,
  xlsx: FileSpreadsheet,
  csv: FileSpreadsheet,
  ppt: Presentation,
  pptx: Presentation,
  jpg: FileImage,
  jpeg: FileImage,
  png: FileImage,
  gif: FileImage,
  webp: FileImage,
  svg: FileImage,
  mp4: FileVideo,
  mov: FileVideo,
  avi: FileVideo,
  mkv: FileVideo,
  mp3: FileAudio,
  wav: FileAudio,
  flac: FileAudio,
  zip: Archive,
  rar: Archive,
  '7z': Archive,
  tar: Archive,
  gz: Archive,
  exe: AppWindow,
  msi: AppWindow,
  js: FileCode2,
  jsx: FileCode2,
  ts: FileCode2,
  tsx: FileCode2,
  go: FileCode2,
  py: FileCode2,
  json: FileCode2,
  html: Globe2,
  htm: Globe2,
  css: Palette,
};

export const FileTypeIcon: React.FC<FileTypeIconProps> = ({
  name,
  isDirectory = false,
  size = 19,
}) => {
  const extension = name.split('.').pop()?.toLowerCase() || '';
  const Icon = isDirectory ? Folder : iconByExtension[extension] || File;
  return <Icon size={size} strokeWidth={1.9} aria-hidden="true" />;
};
