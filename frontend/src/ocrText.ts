// ═══ OCR 文本整理规则 ═════════════════════════════════
// 本地 OCR 按行返回文本; 截图里的段落常被硬换行切成多行, 中文之间也可能被插进
// 空格。这里只做可逆的版式整理, 不改字、不纠错、不做任何联网处理。

export interface OcrCleanupOptions {
  /** 把同一段内被截图宽度折断的行合并成一行; 空行仍保留为分段 */
  mergeLines: boolean;
  /** 去掉汉字/中文标点之间的空格(OCR 常见的"你 好"伪空格) */
  cleanCjkSpaces: boolean;
}

const CJK_CHAR = '\\u3400-\\u4dbf\\u4e00-\\u9fff\\uf900-\\ufaff';
const CJK_PUNCT = '\\u3000-\\u303f\\uff00-\\uffef';
const CJK_LIKE = new RegExp(`[${CJK_CHAR}${CJK_PUNCT}]`);
const CJK_SPACE_BETWEEN = new RegExp(
  `(?<=[${CJK_CHAR}${CJK_PUNCT}])[ \\t\\u3000]+(?=[${CJK_CHAR}${CJK_PUNCT}])`,
  'g',
);

function isCjkLike(ch: string): boolean {
  return CJK_LIKE.test(ch);
}

/** OCR 会把编号/项目列表的每一项识别成独立行; Windows OCR 不返回空行, 这里按行首标记另起一段 */
function looksLikeListItem(line: string): boolean {
  return /^(?:[-*•·▪◦●○]\s*|\d{1,3}\s*[.．、·)）]\s*|[①-⑳]|[一二三四五六七八九十]+[、.．])/.test(
    line,
  );
}

/** 合并 OCR 的两行: 两侧都是中文才直接相接, 其余补一个空格; 行尾连字符拆词直接拼回 */
function joinWrappedLine(prev: string, next: string): string {
  if (prev.endsWith('-') && /^[a-z]/.test(next)) return prev.slice(0, -1) + next;
  const last = prev.slice(-1);
  const first = next.slice(0, 1);
  if (isCjkLike(last) && isCjkLike(first)) return prev + next;
  return prev + ' ' + next;
}

/** 按用户选择的整理选项, 把 OCR 原始行文本整理成可编辑的预览文本 */
export function normalizeOcrText(raw: string, options: OcrCleanupOptions): string {
  const lines = raw
    .replace(/\r\n?/g, '\n')
    .split('\n')
    .map((line) => line.replace(/^[ \t\u3000]+/, '').replace(/[ \t\u3000]+$/, ''));

  let out: string;
  if (!options.mergeLines) {
    out = lines
      .join('\n')
      .replace(/\n{3,}/g, '\n\n')
      .replace(/^\n+|\n+$/g, '');
  } else {
    const paragraphs: string[][] = [];
    let current: string[] = [];
    for (const line of lines) {
      if (line === '') {
        if (current.length > 0) {
          paragraphs.push(current);
          current = [];
        }
        continue;
      }
      if (current.length > 0 && looksLikeListItem(line)) {
        paragraphs.push(current);
        current = [];
      }
      current.push(line);
    }
    if (current.length > 0) paragraphs.push(current);
    out = paragraphs
      .map((parts) => parts.reduce((acc, line) => joinWrappedLine(acc, line)))
      .join('\n\n');
  }
  return options.cleanCjkSpaces ? out.replace(CJK_SPACE_BETWEEN, '') : out;
}

/** 把预览文本按空行拆成多段, 供多段输入模式"按空行拆分添加"使用 */
export function splitOcrParagraphs(text: string): string[] {
  return text
    .replace(/\r\n?/g, '\n')
    .split(/\n[ \t\u3000]*\n+/)
    .map((part) => part.replace(/^\s+|\s+$/g, ''))
    .filter((part) => part.length > 0);
}

/** 供界面提示: 识别结果是否为中文为主(仅用于展示语言名称) */
export function languageLabel(tag: string): string {
  const t = tag.toLowerCase();
  if (t.startsWith('zh-hans') || t === 'zh-cn' || t === 'zh-sg') return '简体中文';
  if (t.startsWith('zh-hant') || t === 'zh-tw' || t === 'zh-hk') return '繁体中文';
  if (t.startsWith('en')) return '英语';
  if (t.startsWith('ja')) return '日语';
  if (t.startsWith('ko')) return '韩语';
  return tag || '自动';
}
