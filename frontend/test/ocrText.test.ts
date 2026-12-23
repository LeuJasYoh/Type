// ═══ OCR 文本整理与分段的回归 ═════════════════════════
// 纯函数, 不依赖 Windows OCR 或浏览器: 钉住"只整理版式、不改字"的边界。

import assert from 'node:assert/strict';
import { test } from 'node:test';

import { languageLabel, normalizeOcrText, splitOcrParagraphs } from '../src/ocrText.ts';

test('① 合并段内换行 + 清理中文空格: 中文直接相接, 英文补空格', () => {
  const raw = '你 好，世 界\n这是第 一 段\n\n第二段\n\nline one\nline two\n';
  const out = normalizeOcrText(raw, { mergeLines: true, cleanCjkSpaces: true });
  assert.equal(out, '你好，世界这是第一段\n\n第二段\n\nline one line two');
});

test('①b 合并换行遇到中英边界时补一个空格, 不把两种文字粘在一起', () => {
  const raw = '第二段\nline one\n世界';
  const out = normalizeOcrText(raw, { mergeLines: true, cleanCjkSpaces: true });
  assert.equal(out, '第二段 line one 世界');
});

test('② 关闭合并换行: 保留行结构, 但仍按选项清理行内中文空格', () => {
  const raw = '你 好\n世 界\n\n  abc  \n';
  const out = normalizeOcrText(raw, { mergeLines: false, cleanCjkSpaces: true });
  assert.equal(out, '你好\n世界\n\nabc');
});

test('③ 关闭清理空格: 保留 OCR 原空格, 只去掉行首尾空白', () => {
  const raw = '  你 好  \n  世 界  ';
  const out = normalizeOcrText(raw, { mergeLines: false, cleanCjkSpaces: false });
  assert.equal(out, '你 好\n世 界');
});

test('④ 英文行尾连字符拆词直接拼回; 普通英文换行补一个空格', () => {
  assert.equal(
    normalizeOcrText('inter-\nnational\nhello\nworld', {
      mergeLines: true,
      cleanCjkSpaces: true,
    }),
    'international hello world',
  );
});

test('⑤ 多个空行折叠成段落分隔, 首尾空白被裁掉', () => {
  const raw = '\n\n第一段\n\n\n\n第二段\n\n';
  const out = normalizeOcrText(raw, { mergeLines: true, cleanCjkSpaces: true });
  assert.equal(out, '第一段\n\n第二段');
  assert.equal(normalizeOcrText('  \n\n  ', { mergeLines: true, cleanCjkSpaces: true }), '');
});

test('⑥ CRLF 与单独 CR 都按换行处理', () => {
  assert.equal(
    normalizeOcrText('第一行\r\n第二行\r第三行', {
      mergeLines: false,
      cleanCjkSpaces: true,
    }),
    '第一行\n第二行\n第三行',
  );
});

test('⑦ 按空行拆分: 去掉每段首尾空白与空段', () => {
  assert.deepEqual(splitOcrParagraphs(' 第一段 \n\n第二段\n \n\n\n第三段\n'), [
    '第一段',
    '第二段',
    '第三段',
  ]);
  assert.deepEqual(splitOcrParagraphs('只有一段'), ['只有一段']);
  assert.deepEqual(splitOcrParagraphs(' \n\n '), []);
});

test('⑧ 拆分只认空行: 段内单换行仍留在同一段', () => {
  assert.deepEqual(splitOcrParagraphs('第一行\n第二行\n\n下一段'), ['第一行\n第二行', '下一段']);
});

test('⑧b 编号/项目列表每项另起一段, 不被合并换行粘成一行', () => {
  const raw = '1. 第一项内容\n2. 第二项内容\n3. 第三项内容';
  const out = normalizeOcrText(raw, { mergeLines: true, cleanCjkSpaces: true });
  assert.equal(out, '1. 第一项内容\n\n2. 第二项内容\n\n3. 第三项内容');
  assert.deepEqual(splitOcrParagraphs(out), ['1. 第一项内容', '2. 第二项内容', '3. 第三项内容']);
  // 项目符号与中文编号同样按项拆分
  assert.equal(
    normalizeOcrText('• 苹果\n• 香蕉\n\n一、总则\n二、细则', {
      mergeLines: true,
      cleanCjkSpaces: true,
    }),
    '• 苹果\n\n• 香蕉\n\n一、总则\n\n二、细则',
  );
});

test('⑨ 语言标签只用于展示, 未知标签原样返回', () => {
  assert.equal(languageLabel('zh-Hans-CN'), '简体中文');
  assert.equal(languageLabel('zh-CN'), '简体中文');
  assert.equal(languageLabel('zh-Hant-TW'), '繁体中文');
  assert.equal(languageLabel('en-US'), '英语');
  assert.equal(languageLabel('ja-JP'), '日语');
  assert.equal(languageLabel('ko-KR'), '韩语');
  assert.equal(languageLabel('fr-FR'), 'fr-FR');
  assert.equal(languageLabel(''), '自动');
});
