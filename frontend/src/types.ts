// ─── 与 Go 端共享的状态契约 ───────────────────────────
// internal/typing/typing.go 中 TypingPhase / TypingStatus 的镜像, 修改须双端同步。

/** 输入流程阶段 */
export type TypingPhase =
  'idle' | 'countdown' | 'typing' | 'waiting' | 'success' | 'error' | 'cancel';

/** 输入状态 (Go 端序列化无 omitempty, 字段恒存在) */
export interface TypingStatus {
  phase: TypingPhase;
  message: string;
  /** 0-100, -1 表示隐藏 */
  progress: number;
  /** 倒计时剩余秒数 */
  secondsLeft: number;
  /** 目标窗口预览: 当前前台窗口标题(倒计时期间逐拍刷新); 执行后为锁定的实际注入目标 */
  targetWindow: string;
  /** 多段输入当前段号(1 起); 单段任务恒为 0 */
  segmentIndex: number;
  /** 多段任务总段数; 单段任务恒为 0 */
  segmentCount: number;
  /** 已完整输入的段数 */
  segmentsDone: number;
}

/** 本地 OCR 识别结果 */
export interface OcrResult {
  /** 识别出的原始文本, 行间以 \n 分隔 */
  text: string;
  /** 实际使用的识别语言标签 */
  language: string;
  /** 非空时为需要用户留意的提示(低置信度、部分区域未识别等) */
  warning: string;
}
