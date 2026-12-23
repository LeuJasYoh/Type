// ═══ OCR 弹窗文件切换状态机的回归 ═════════════════════
// Vue 组件没有浏览器挂载环境, 这里直接钉住 OcrDialog 源码里的状态转移顺序:
// 新文件必须先复位上一张图和 busy, 非法文件才能直接返回; 否则旧识别任务的
// finally 因代数已变而不会复位, 界面会永久卡在"正在识别截图…"。

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const source = readFileSync(new URL('../src/components/OcrDialog.vue', import.meta.url), 'utf8');

function functionBody(name: string): string {
  const start = source.indexOf(`function ${name}(`);
  assert.ok(start >= 0, `missing function ${name}`);
  const rest = source.slice(start);
  const end = rest.indexOf('\n}\n');
  assert.ok(end >= 0, `unterminated function ${name}`);
  return rest.slice(0, end + 3);
}

test('OCR 弹窗: 新文件到达先复位 busy 与旧图, 再校验文件', () => {
  const body = functionBody('handleFile');
  const reset = body.indexOf('isReading.value = false;');
  const busy = body.indexOf('recognizing.value = false;');
  const clear = body.indexOf('resetImage();');
  const validate = body.indexOf('validateOcrImage(file)');
  assert.ok(reset >= 0 && busy >= 0 && clear >= 0 && validate >= 0, 'handleFile 缺少复位/校验步骤');
  assert.ok(reset < validate && busy < validate && clear < validate, '必须在校验前复位 busy/旧图');
  assert.ok(body.indexOf('const my = ++seq;') < validate, '必须先递增代数再校验');
  const invalid = body.match(/if \(invalid\) \{([\s\S]*?)\n  \}/);
  assert.ok(invalid, '缺少非法文件分支');
  assert.match(invalid[1], /errorMsg\.value = invalid;/);
  assert.match(invalid[1], /return;/);
  assert.doesNotMatch(invalid[1], /recognizing\.value = true|runRecognize|isReading\.value = true/);
});

test('OCR 弹窗: resetImage 清空缩略图、原文、预览与警告', () => {
  const body = functionBody('resetImage');
  for (const field of [
    'imageUrl.value',
    'fileName.value',
    'rawText.value',
    'ocrText.value',
    'warning.value',
    'detectedLanguage.value',
  ]) {
    assert.ok(body.includes(`${field} = '';`), `resetImage 未清空 ${field}`);
  }
  assert.ok(body.includes('fileSize.value = 0;'), 'resetImage 未清空 fileSize.value');
});

test('OCR 弹窗: 初次挂载只启动一次识别, 语言枚举不阻塞也不重复识别', () => {
  const start = source.indexOf('onMounted(async () => {');
  const end = source.indexOf('\n});', start);
  assert.ok(start >= 0 && end > start, '缺少 onMounted');
  const body = source.slice(start, end);
  assert.equal((body.match(/handleFile\(props\.incomingFile\)/g) ?? []).length, 1);
  assert.ok(body.indexOf('handleFile(props.incomingFile)') < body.indexOf('getOcrLanguages()'));
  assert.match(body, /if \(!unmounted\) languages\.value = list;/);
});

test('OCR 弹窗: 卸载后递增代数并禁止异步结果回填', () => {
  const start = source.indexOf('onUnmounted(() => {');
  const end = source.indexOf('\n});', start);
  assert.ok(start >= 0 && end > start, '缺少 onUnmounted');
  const body = source.slice(start, end);
  assert.match(body, /unmounted = true;/);
  assert.match(body, /seq \+= 1;/);
  const mount = source.slice(source.indexOf('onMounted(async () => {'));
  assert.match(mount, /if \(!unmounted\) languages\.value = list;/);
});
