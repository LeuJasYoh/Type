// ═══ 截图输入前置校验的回归 ═══════════════════════════
// 上限与后端保持一致; 这里钉住边界, 避免超大文件/不支持格式进入 IPC 才失败。

import assert from 'node:assert/strict';
import { test } from 'node:test';

import { MAX_OCR_IMAGE_BYTES, OCR_ACCEPT, validateOcrImage } from '../src/ocrInput.ts';

test('① 五种位图格式在大小合法时通过', () => {
  for (const type of ['image/png', 'image/jpeg', 'image/bmp', 'image/gif', 'image/tiff']) {
    assert.equal(validateOcrImage({ type, size: 1024 }), '', `${type} 应当通过`);
    assert.ok(OCR_ACCEPT.includes(type), `accept 属性缺少 ${type}`);
  }
});

test('② 不支持的格式被拒绝', () => {
  assert.equal(
    validateOcrImage({ type: 'image/webp', size: 1024 }),
    '不支持的图片格式，请使用 PNG、JPEG、BMP、GIF 或 TIFF 截图',
  );
  assert.equal(validateOcrImage({ type: '', size: 1024 }).length > 0, true);
});

test('③ 空文件被拒绝', () => {
  assert.equal(validateOcrImage({ type: 'image/png', size: 0 }), '图片内容为空');
});

test('④ 20 MB 是闭区间上限', () => {
  assert.equal(validateOcrImage({ type: 'image/png', size: MAX_OCR_IMAGE_BYTES }), '');
  assert.equal(
    validateOcrImage({ type: 'image/png', size: MAX_OCR_IMAGE_BYTES + 1 }),
    '图片过大，上限为 20 MB',
  );
});
