<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import { errMsg, getOcrLanguages, recognizeImage } from '../ipc';
import { OCR_ACCEPT, readOcrImage, validateOcrImage } from '../ocrInput';
import { languageLabel, normalizeOcrText, splitOcrParagraphs } from '../ocrText';

const props = defineProps<{
  mode: 'single' | 'multi';
  /** 主界面捕获到截图粘贴后传入的文件; 变化时自动加载并识别 */
  incomingFile: File | null;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'apply', payload: { text: string; split: boolean }): void;
}>();

const fileInput = ref<HTMLInputElement | null>(null);
const panel = ref<HTMLElement | null>(null);

const languages = ref<string[]>([]);
const language = ref('');

const imageUrl = ref('');
const fileName = ref('');
const fileSize = ref(0);
const isReading = ref(false);
const recognizing = ref(false);
const errorMsg = ref('');
const warning = ref('');
const detectedLanguage = ref('');
const rawText = ref('');
const ocrText = ref('');

const mergeLines = ref(true);
const cleanCjkSpaces = ref(true);

// 每换一张图/重新识别都换一代, 迟到的识别结果不得覆盖新图
let seq = 0;
let unmounted = false;

const busy = computed(() => isReading.value || recognizing.value);
const hasImage = computed(() => imageUrl.value !== '');
const hasText = computed(() => ocrText.value.replace(/\r/g, '').length > 0);
const charCount = computed(() => Array.from(ocrText.value).length);
const paragraphs = computed(() => splitOcrParagraphs(ocrText.value));
const canSplit = computed(() => paragraphs.value.length > 1);
const detectedLabel = computed(() =>
  detectedLanguage.value
    ? `${languageLabel(detectedLanguage.value)}（${detectedLanguage.value}）`
    : '',
);
const sizeLabel = computed(() => {
  if (fileSize.value < 1024) return `${fileSize.value} B`;
  if (fileSize.value < 1024 * 1024) return `${(fileSize.value / 1024).toFixed(1)} KB`;
  return `${(fileSize.value / 1024 / 1024).toFixed(1)} MB`;
});

function pickFile(): void {
  fileInput.value?.click();
}

function applyCleanup(): void {
  ocrText.value = normalizeOcrText(rawText.value, {
    mergeLines: mergeLines.value,
    cleanCjkSpaces: cleanCjkSpaces.value,
  });
}

function toggleCleanup(which: 'merge' | 'clean'): void {
  if (which === 'merge') mergeLines.value = !mergeLines.value;
  else cleanCjkSpaces.value = !cleanCjkSpaces.value;
  applyCleanup();
}

// 清掉上一张图及其结果。新图校验失败/读取失败时必须走这里, 否则旧缩略图、
// 旧识别文本和“填入输入框”仍留着, 用户可能把上一张截图的内容填进正文;
// 同时把 busy 复位, 避免旧识别任务因代数已变而在 finally 里不再负责复位。
function resetImage(): void {
  imageUrl.value = '';
  fileName.value = '';
  fileSize.value = 0;
  rawText.value = '';
  ocrText.value = '';
  warning.value = '';
  detectedLanguage.value = '';
}

async function runRecognize(my: number): Promise<void> {
  if (!imageUrl.value) return;
  recognizing.value = true;
  errorMsg.value = '';
  warning.value = '';
  try {
    const res = await recognizeImage(imageUrl.value, language.value);
    if (my !== seq) return;
    rawText.value = res.text ?? '';
    detectedLanguage.value = res.language ?? '';
    warning.value = res.warning ?? '';
    applyCleanup();
  } catch (err: unknown) {
    if (my !== seq) return;
    errorMsg.value = errMsg(err);
    rawText.value = '';
    ocrText.value = '';
    warning.value = '';
    detectedLanguage.value = '';
  } finally {
    if (my === seq) recognizing.value = false;
  }
}

async function handleFile(file: File): Promise<void> {
  const my = ++seq;
  isReading.value = false;
  recognizing.value = false;
  resetImage();
  const invalid = validateOcrImage(file);
  if (invalid) {
    errorMsg.value = invalid;
    return;
  }
  isReading.value = true;
  errorMsg.value = '';
  try {
    const url = await readOcrImage(file);
    if (my !== seq) return;
    imageUrl.value = url;
    fileName.value = file.name || '剪贴板截图';
    fileSize.value = file.size;
    isReading.value = false;
    await runRecognize(my);
  } catch (err: unknown) {
    if (my !== seq) return;
    isReading.value = false;
    errorMsg.value = errMsg(err);
  }
}

function onFileChange(e: Event): void {
  const target = e.target as HTMLInputElement;
  const file = target.files?.[0];
  if (file) void handleFile(file);
  target.value = '';
}

function onDrop(e: DragEvent): void {
  e.preventDefault();
  const file = e.dataTransfer?.files?.[0];
  if (file) void handleFile(file);
}

function onDragOver(e: DragEvent): void {
  e.preventDefault();
}

function reRecognize(): void {
  if (busy.value || !hasImage.value) return;
  void runRecognize(++seq);
}

function apply(split: boolean): void {
  if (!hasText.value) return;
  emit('apply', { text: ocrText.value, split });
}

function close(): void {
  emit('close');
}

function onKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape') close();
}

watch(
  () => props.incomingFile,
  (file) => {
    if (file) void handleFile(file);
  },
);

onMounted(async () => {
  window.addEventListener('keydown', onKeydown);
  // 首张截图不必等语言枚举(真机约 3~4 秒)才显示/识别; 两个 IPC 并行即可。
  // 之前 await 完再对当前 incomingFile 调一次 handleFile, 会和 watch 各启动
  // 一次识别, 重复跑两遍 PowerShell。
  if (props.incomingFile) void handleFile(props.incomingFile);
  void nextTick(() => panel.value?.focus());
  void (async () => {
    try {
      const list = await getOcrLanguages();
      if (!unmounted) languages.value = list;
    } catch {
      // 语言列表读不到时保留"自动"选项, 真正的识别错误在点识别/粘贴后呈现
    }
  })();
  await nextTick();
  if (!unmounted) panel.value?.focus();
});

onUnmounted(() => {
  unmounted = true;
  window.removeEventListener('keydown', onKeydown);
  seq += 1;
});
</script>

<template>
  <div class="ocr-overlay" @click.self="close">
    <section
      ref="panel"
      class="ocr-panel"
      role="dialog"
      aria-modal="true"
      aria-label="图片识别"
      tabindex="-1"
    >
      <header class="ocr-header">
        <div>
          <div class="ocr-title">图片识别</div>
          <div class="ocr-subtitle">使用 Windows 本地 OCR · 截图不会上传</div>
        </div>
        <button
          type="button"
          class="icon-btn"
          title="关闭"
          aria-label="关闭图片识别"
          @click="close"
        >
          <svg
            width="15"
            height="15"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.8"
            stroke-linecap="round"
            aria-hidden
          >
            <line x1="18" y1="6" x2="6" y2="18" />
            <line x1="6" y1="6" x2="18" y2="18" />
          </svg>
        </button>
      </header>

      <input
        ref="fileInput"
        type="file"
        class="ocr-file-input"
        :accept="OCR_ACCEPT"
        tabindex="-1"
        aria-hidden="true"
        @change="onFileChange"
      />

      <button
        type="button"
        class="ocr-drop"
        :class="{ 'has-image': hasImage }"
        :disabled="busy"
        :title="
          hasImage ? '点击更换图片，或直接拖入 / 粘贴新截图' : '点击选择图片，或直接拖入 / 粘贴截图'
        "
        @click="pickFile"
        @drop="onDrop"
        @dragover="onDragOver"
      >
        <template v-if="hasImage">
          <img class="ocr-thumb" :src="imageUrl" :alt="fileName" />
          <span class="ocr-drop-copy">
            <span class="ocr-drop-main">{{ fileName }}</span>
            <span class="ocr-drop-hint">{{ sizeLabel }} · 点击更换，或拖入 / 粘贴新截图</span>
          </span>
        </template>
        <template v-else>
          <span class="ocr-drop-icon" aria-hidden>
            <svg
              width="24"
              height="24"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
              stroke-linejoin="round"
            >
              <rect x="3" y="4" width="18" height="16" rx="2.5" />
              <circle cx="8.5" cy="9.5" r="1.6" />
              <path d="M21 15.5l-4.5-4.5L7 20" />
            </svg>
          </span>
          <span class="ocr-drop-copy">
            <span class="ocr-drop-main">粘贴截图（Ctrl+V）、拖入图片，或点击选择</span>
            <span class="ocr-drop-hint">支持 PNG / JPEG / BMP / GIF / TIFF，最大 20 MB</span>
          </span>
        </template>
      </button>

      <div class="ocr-controls">
        <label class="ocr-lang-label" for="ocrLanguage">识别语言</label>
        <select id="ocrLanguage" v-model="language" class="ocr-select" :disabled="busy">
          <option value="">自动（简体中文优先）</option>
          <option v-for="tag in languages" :key="tag" :value="tag">
            {{ languageLabel(tag) }}（{{ tag }}）
          </option>
        </select>
        <button
          type="button"
          class="ocr-mini-btn"
          :disabled="busy || !hasImage"
          title="按当前语言重新识别这张图片"
          @click="reRecognize"
        >
          重新识别
        </button>
      </div>

      <div class="ocr-cleanup-row">
        <button
          type="button"
          class="pill-toggle"
          role="switch"
          :class="{ on: mergeLines }"
          :aria-checked="mergeLines"
          title="把同一段里被截图宽度折断的行合并成一行；空行仍保留为分段"
          @click="toggleCleanup('merge')"
        >
          <span class="pill-dot" aria-hidden></span>
          <span>合并段内换行</span>
        </button>
        <button
          type="button"
          class="pill-toggle"
          role="switch"
          :class="{ on: cleanCjkSpaces }"
          :aria-checked="cleanCjkSpaces"
          title="去掉 OCR 在汉字、中文标点之间插入的多余空格"
          @click="toggleCleanup('clean')"
        >
          <span class="pill-dot" aria-hidden></span>
          <span>清理中文空格</span>
        </button>
        <span class="ocr-cleanup-hint">切换会按原文重新整理</span>
      </div>

      <div class="ocr-result-head">
        <span class="ocr-result-label">识别结果（可编辑）</span>
        <span class="ocr-result-meta">
          <template v-if="detectedLabel">识别语言：{{ detectedLabel }} · </template
          >{{ charCount }} 个字符
        </span>
      </div>
      <div class="ocr-result-wrap" :class="{ busy: recognizing }">
        <textarea
          v-model="ocrText"
          class="ocr-result"
          spellcheck="false"
          placeholder="识别结果会显示在这里，也可以直接在此修改。"
          :aria-busy="recognizing"
        ></textarea>
        <div v-if="recognizing" class="ocr-busy" role="status">
          <span class="ocr-spinner" aria-hidden></span>
          正在识别截图…
        </div>
      </div>

      <div v-if="errorMsg" class="ocr-message ocr-error" role="alert">{{ errorMsg }}</div>
      <div v-if="warning" class="ocr-message ocr-warning" role="status">{{ warning }}</div>

      <footer class="ocr-footer">
        <button type="button" class="btn btn-secondary ocr-cancel" @click="close">关闭</button>
        <template v-if="mode === 'multi'">
          <button
            v-if="canSplit"
            type="button"
            class="btn btn-secondary ocr-split"
            :disabled="!hasText || recognizing || isReading"
            title="按空行拆成多段，依次追加到多段输入列表"
            @click="apply(true)"
          >
            按空行拆分添加（{{ paragraphs.length }} 段）
          </button>
          <button
            type="button"
            class="btn btn-primary"
            :disabled="!hasText || recognizing || isReading"
            @click="apply(false)"
          >
            添加为一段
          </button>
        </template>
        <button
          v-else
          type="button"
          class="btn btn-primary"
          :disabled="!hasText || recognizing || isReading"
          @click="apply(false)"
        >
          填入输入框
        </button>
      </footer>
    </section>
  </div>
</template>

<style scoped>
.ocr-overlay {
  position: fixed;
  inset: 0;
  z-index: 50;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 12px;
  background: color-mix(in oklab, oklch(15% 0.01 250) 42%, transparent);
  backdrop-filter: blur(5px);
  -webkit-backdrop-filter: blur(5px);
  animation: ocr-fade-in 0.16s ease both;
}
.ocr-panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
  max-width: 520px;
  height: min(520px, calc(100vh - 24px));
  padding: 12px 14px;
  border: 1px solid var(--glass-border);
  border-radius: calc(14px * var(--ui-scale));
  background: color-mix(in oklab, var(--surface) 88%, transparent);
  backdrop-filter: blur(28px) saturate(1.35);
  -webkit-backdrop-filter: blur(28px) saturate(1.35);
  box-shadow:
    0 24px 60px -24px oklch(15% 0.03 250 / 0.55),
    inset 0 1px 0 var(--glass-highlight);
  overflow-y: auto;
  outline: none;
  animation: ocr-pop-in 0.18s cubic-bezier(0.2, 0.8, 0.2, 1) both;
}
@keyframes ocr-fade-in {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}
@keyframes ocr-pop-in {
  from {
    opacity: 0;
    transform: translateY(8px) scale(0.985);
  }
  to {
    opacity: 1;
    transform: translateY(0) scale(1);
  }
}
.ocr-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
  flex-shrink: 0;
}
.ocr-title {
  font-size: 15px;
  font-weight: 600;
  letter-spacing: -0.1px;
  color: var(--text-title);
}
.ocr-subtitle {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--text-muted);
}
.ocr-file-input {
  display: none;
}
.ocr-drop {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
  width: 100%;
  padding: 8px 10px;
  border: 1px dashed var(--border-strong);
  border-radius: calc(10px * var(--ui-scale));
  background: color-mix(in oklab, var(--surface) 32%, transparent);
  color: var(--text-secondary);
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: all var(--transition);
}
.ocr-drop:hover:not(:disabled) {
  border-color: var(--accent-line);
  background: var(--accent-soft);
}
.ocr-drop:focus-visible,
.ocr-mini-btn:focus-visible,
.ocr-select:focus-visible,
.ocr-result:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
.ocr-drop:disabled {
  cursor: default;
  opacity: 0.65;
}
.ocr-drop.has-image {
  border-style: solid;
  border-color: var(--glass-border);
  background: var(--glass);
}
.ocr-thumb {
  width: 86px;
  height: 50px;
  flex-shrink: 0;
  object-fit: cover;
  border: 1px solid var(--glass-border);
  border-radius: calc(6px * var(--ui-scale));
  background: var(--surface-2);
}
.ocr-drop-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  flex-shrink: 0;
  border-radius: calc(9px * var(--ui-scale));
  background: var(--accent-soft);
  color: var(--accent-text);
}
.ocr-drop-copy {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}
.ocr-drop-main {
  font-size: 12px;
  font-weight: 500;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ocr-drop-hint {
  font-size: 10.5px;
  color: var(--text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ocr-controls {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-shrink: 0;
}
.ocr-lang-label {
  flex-shrink: 0;
  font-size: 11.5px;
  color: var(--text-secondary);
}
.ocr-select {
  flex: 1;
  min-width: 0;
  height: calc(28px * var(--ui-scale));
  padding: 0 6px;
  border: 1px solid var(--glass-border);
  border-radius: calc(7px * var(--ui-scale));
  background: color-mix(in oklab, var(--surface) 55%, transparent);
  color: var(--text-primary);
  font: inherit;
  font-size: 11.5px;
  outline: none;
}
.ocr-select:disabled {
  opacity: 0.6;
}
.ocr-mini-btn {
  flex-shrink: 0;
  height: calc(28px * var(--ui-scale));
  padding: 0 calc(10px * var(--ui-scale));
  border: 1px solid var(--glass-border);
  border-radius: calc(7px * var(--ui-scale));
  background: color-mix(in oklab, var(--surface) 24%, transparent);
  color: var(--text-secondary);
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
  transition: all var(--transition);
}
.ocr-mini-btn:hover:not(:disabled) {
  border-color: var(--accent-line);
  color: var(--accent-text);
}
.ocr-mini-btn:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}
.ocr-cleanup-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  flex-shrink: 0;
}
.ocr-cleanup-hint {
  margin-left: auto;
  font-size: 10.5px;
  color: var(--text-muted);
  white-space: nowrap;
}
.ocr-result-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  flex-shrink: 0;
}
.ocr-result-label {
  flex-shrink: 0;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--text-secondary);
}
.ocr-result-meta {
  min-width: 0;
  font-size: 10.5px;
  color: var(--text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-variant-numeric: tabular-nums;
}
.ocr-result-wrap {
  position: relative;
  flex: 1 1 auto;
  min-height: 120px;
  border: 1px solid var(--glass-border);
  border-radius: calc(10px * var(--ui-scale));
  background: color-mix(in oklab, var(--surface) 38%, transparent);
  box-shadow: inset 0 1px 0 var(--glass-highlight);
  overflow: hidden;
  transition:
    border-color var(--transition),
    box-shadow var(--transition);
}
.ocr-result-wrap:focus-within {
  border-color: color-mix(in oklab, var(--accent) 62%, transparent);
  box-shadow:
    0 0 0 2px var(--ring),
    inset 0 1px 0 var(--glass-highlight);
}
.ocr-result {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  padding: 8px 10px;
  border: 0;
  background: transparent;
  color: var(--text-primary);
  caret-color: var(--accent);
  font: inherit;
  font-size: 13px;
  line-height: 1.55;
  resize: none;
  outline: none;
}
.ocr-result::placeholder {
  color: var(--text-muted);
}
.ocr-busy {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  background: color-mix(in oklab, var(--surface) 68%, transparent);
  backdrop-filter: blur(2px);
  -webkit-backdrop-filter: blur(2px);
  color: var(--text-secondary);
  font-size: 12.5px;
}
.ocr-spinner {
  width: 15px;
  height: 15px;
  border: 2px solid var(--accent-line);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: ocr-spin 0.8s linear infinite;
}
@keyframes ocr-spin {
  to {
    transform: rotate(360deg);
  }
}
.ocr-message {
  flex-shrink: 0;
  padding: 6px 8px;
  border: 1px solid transparent;
  border-radius: calc(7px * var(--ui-scale));
  font-size: 11.5px;
  line-height: 1.45;
  overflow-wrap: anywhere;
}
.ocr-error {
  border-color: var(--danger-line);
  background: var(--danger-soft);
  color: var(--danger-text);
}
.ocr-warning {
  border-color: var(--accent-line);
  background: var(--accent-soft);
  color: var(--accent-text);
}
.ocr-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 8px;
  flex-shrink: 0;
}
.ocr-footer .btn {
  height: calc(32px * var(--ui-scale));
  padding: 0 calc(13px * var(--ui-scale));
  font-size: 12px;
}
.ocr-cancel {
  margin-right: auto;
}
@media (prefers-reduced-motion: reduce) {
  .ocr-overlay,
  .ocr-panel,
  .ocr-spinner {
    animation: none;
  }
}
</style>
