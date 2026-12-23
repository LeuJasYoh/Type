// ═══ 截图输入的前置校验 ═══════════════════════════════
// 只接受本机 Windows OCR 能解码的位图格式; 上限 20 MB 与后端保持一致,
// 避免把超大文件塞进 IPC 后才在 Go 端失败。

export const MAX_OCR_IMAGE_BYTES = 20 * 1024 * 1024;

export const OCR_ACCEPT = 'image/png,image/jpeg,image/bmp,image/gif,image/tiff';

const ALLOWED_TYPES = new Set(['image/png', 'image/jpeg', 'image/bmp', 'image/gif', 'image/tiff']);

export function validateOcrImage(file: { type: string; size: number }): string {
  if (!ALLOWED_TYPES.has(file.type)) {
    return '不支持的图片格式，请使用 PNG、JPEG、BMP、GIF 或 TIFF 截图';
  }
  if (file.size <= 0) return '图片内容为空';
  if (file.size > MAX_OCR_IMAGE_BYTES) return '图片过大，上限为 20 MB';
  return '';
}

/** 读取为 data URL, 由 Go 端剥离前缀并解码 */
export function readOcrImage(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ''));
    reader.onerror = () => reject(new Error('读取图片失败'));
    reader.readAsDataURL(file);
  });
}
