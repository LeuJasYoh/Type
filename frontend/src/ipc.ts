// ═══ IPC Bridge ═══════════════════════════════════════
// Go 端经 mygo.BindAs + PreloadScript shim 注入到 window 的全局函数(均返回 Promise)。

import type { OcrResult, TypingStatus } from './types';

declare global {
  interface Window {
    /** 启动输入: text 内容, delay 倒计时秒数, forceRaw 是否绕过剪贴板降级, textDirect 是否文本直投 */
    startTyping(text: string, delay: number, forceRaw: boolean, textDirect: boolean): Promise<string>;
    /** 取消当前输入 */
    cancelTyping(): Promise<string>;
    /** 切换窗口置顶, 返回新状态 */
    toggleTopmost(): Promise<boolean>;
    /** 读回当前置顶状态(界面重载后同步按钮用) */
    getTopmost(): Promise<boolean>;
    /** 轮询读取当前输入状态 */
    getTypingStatus(): Promise<TypingStatus>;
    /** 启动多段输入: 每段依次输入, 段间等待继续指令 */
    startQueueTyping(segments: string[], delay: number, forceRaw: boolean, textDirect: boolean): Promise<string>;
    /** 多段输入等待期间继续下一段 */
    continueTyping(): Promise<string>;
    /** 读取本机已安装的 OCR 语言标签 */
    getOcrLanguages(): Promise<string[]>;
    /** 识别一张截图: imageBase64 为 data URL 或纯 base64, language 为空表示自动选择 */
    recognizeImage(imageBase64: string, language: string): Promise<OcrResult>;
    /** 读取全局快捷键状态: 空串表示 Ctrl+Alt+Enter 已就绪, 非空为注册失败原因 */
    getHotkeyStatus(): Promise<string>;
  }
}

/** 从 webview reject 中提取可读错误消息 */
export function errMsg(err: unknown): string {
  if (err instanceof Error && err.message) return err.message;
  if (typeof err === 'string' && err) return err;
  return '操作失败';
}

export const startTyping = (text: string, delay: number, forceRaw: boolean, textDirect: boolean) =>
  window.startTyping(text, delay, forceRaw, textDirect);

export const cancelTyping = () => window.cancelTyping();

export const toggleTopmost = () => window.toggleTopmost();

export const getTopmost = () => window.getTopmost();

export const getTypingStatus = () => window.getTypingStatus();

export const startQueueTyping = (segments: string[], delay: number, forceRaw: boolean, textDirect: boolean) =>
  window.startQueueTyping(segments, delay, forceRaw, textDirect);

export const continueTyping = () => window.continueTyping();

export const getOcrLanguages = () => window.getOcrLanguages();

export const recognizeImage = (imageBase64: string, language: string) => window.recognizeImage(imageBase64, language);

export const getHotkeyStatus = () => window.getHotkeyStatus();
