// ═══ useTypingTask 的状态迁移回归 ═══════════════════════
// 这份测试只为"定时器 + IPC 轮询"那座状态机存在, 不引入测试框架: 用 Node
// 自带的测试跑器直接跑 TS(见 package.json 的 test 脚本与 test/ts-resolve.mjs)。
// window / document 与定时器都在这里打桩, 时间由 advance() 手动推进, 所以
// 断言不依赖真实时钟, 也不依赖 WebView2。

// 钉住的四条既有行为(改轮询前先读这些用例):
//   ① 启动后立刻显示倒计时, 不等第一次轮询
//   ② 终止态停轮询并复位运行标志
//   ③ 取消后不恢复轮询
//   ④ 挂载时同步后端状态(页面重载后接回仍在跑的任务)
// 另有两条防回归: 迟到的响应不得覆盖用户刚做出的操作; 重启轮询不得产生第二条链。

import assert from 'node:assert/strict';
import { beforeEach, test } from 'node:test';

import { effectScope } from 'vue';

import { useTypingTask } from '../src/composables/useTypingTask.ts';
import { errMsg } from '../src/ipc.ts';
import type { TypingPhase, TypingStatus } from '../src/types.ts';

type Handler = () => void;
type Deferred = { resolve: (s: TypingStatus) => void; reject: (e: unknown) => void };

function makeStatus(phase: TypingPhase, over: Partial<TypingStatus> = {}): TypingStatus {
  return {
    phase,
    message: `msg:${phase}`,
    progress: -1,
    secondsLeft: 0,
    targetWindow: '',
    segmentIndex: 0,
    segmentCount: 0,
    segmentsDone: 0,
    ...over,
  };
}

const COUNTDOWN = (): TypingStatus =>
  makeStatus('countdown', {
    message: '剩余 5 秒 — 请聚焦目标窗口...',
    secondsLeft: 5,
    targetWindow: '目标窗口 A',
  });

let now = 0;
let seq = 0;
let calls = 0;
let starts = 0;
let queueStarts = 0;
let queueArgs: unknown[] | null = null;
let queueError: string | null = null;
let continues = 0;
let continueError: string | null = null;
let startBlocked = false; // 置位后 startTyping 挂起, 由用例手动放行(模拟"等待后端返回")
let startError: string | null = null; // 非空时后端拒绝启动, 以字符串 reject(兼容历史绑定的字符串形态)
let pendingStart: ((v: string) => void) | null = null;
let reply: TypingStatus | null = null; // 非空即立即应答; 为空则把请求挂起, 由用例手动放行
let timers: Map<number, { at: number; fn: Handler }>;
let inflight: Deferred[];
let docListeners: Map<string, Set<Handler>>;
let winListeners: Map<string, Set<Handler>>;

const settle = (): Promise<void> => new Promise((r) => setImmediate(r));

function bind(map: Map<string, Set<Handler>>, type: string, fn: Handler): void {
  if (!map.has(type)) map.set(type, new Set());
  map.get(type)!.add(fn);
}

function fire(map: Map<string, Set<Handler>>, type: string): void {
  for (const fn of [...(map.get(type) ?? [])]) fn();
}

function unbind(map: Map<string, Set<Handler>>, type: string, fn: Handler): void {
  map.get(type)?.delete(fn);
}

// advance 推进假时钟: 按到期顺序逐拍触发, 每拍之后让微任务跑完
async function advance(ms: number): Promise<void> {
  const target = now + ms;
  for (;;) {
    let pick: number | null = null;
    let at = Number.POSITIVE_INFINITY;
    for (const [id, t] of timers) {
      if (t.at <= target && t.at < at) {
        at = t.at;
        pick = id;
      }
    }
    if (pick === null) break;
    const t = timers.get(pick)!;
    timers.delete(pick);
    now = t.at;
    t.fn();
    await settle();
  }
  now = target;
  await settle();
}

beforeEach(() => {
  now = 0;
  seq = 0;
  calls = 0;
  starts = 0;
  queueStarts = 0;
  queueArgs = null;
  queueError = null;
  continues = 0;
  continueError = null;
  startBlocked = false;
  startError = null;
  pendingStart = null;
  reply = null;
  timers = new Map();
  inflight = [];
  docListeners = new Map();
  winListeners = new Map();

  const win = {
    setTimeout: (fn: Handler, ms = 0): number => {
      const id = ++seq;
      timers.set(id, { at: now + Math.max(0, ms), fn });
      return id;
    },
    clearTimeout: (id: number): void => {
      timers.delete(id);
    },
    clearInterval: (id: number): void => {
      timers.delete(id);
    },
    addEventListener: (type: string, fn: Handler): void => bind(winListeners, type, fn),
    removeEventListener: (type: string, fn: Handler): void => unbind(winListeners, type, fn),
    startTyping: (): Promise<string> => {
      starts += 1;
      if (startError) return Promise.reject(startError);
      if (startBlocked) {
        return new Promise<string>((resolve) => {
          pendingStart = resolve;
        });
      }
      return Promise.resolve('started');
    },
    startQueueTyping: (
      segments: string[],
      delay: number,
      forceRaw: boolean,
      textDirect: boolean,
    ): Promise<string> => {
      queueStarts += 1;
      queueArgs = [segments, delay, forceRaw, textDirect];
      if (queueError) return Promise.reject(queueError);
      return Promise.resolve('started');
    },
    continueTyping: (): Promise<string> => {
      continues += 1;
      if (continueError) return Promise.reject(continueError);
      return Promise.resolve('resumed');
    },
    cancelTyping: (): Promise<string> => Promise.resolve('cancelled'),
    getTypingStatus: (): Promise<TypingStatus> => {
      calls += 1;
      if (reply) return Promise.resolve(reply);
      return new Promise<TypingStatus>((resolve, reject) => {
        inflight.push({ resolve, reject });
      });
    },
  };
  const doc = {
    addEventListener: (type: string, fn: Handler): void => bind(docListeners, type, fn),
    removeEventListener: (type: string, fn: Handler): void => unbind(docListeners, type, fn),
  };
  Object.assign(globalThis, { window: win, document: doc });
});

test('① 启动后立刻显示倒计时, 不等第一次轮询', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();
  assert.equal(t.status.value.phase, 'idle');

  reply = COUNTDOWN();
  await t.start('你好', 5, false, false);

  assert.equal(t.status.value.phase, 'countdown');
  assert.equal(t.status.value.secondsLeft, 5);
  assert.equal(t.status.value.message, '剩余 5 秒 — 请聚焦目标窗口...');
  assert.equal(t.isRunning.value, true);

  await advance(10);
  assert.equal(t.status.value.targetWindow, '目标窗口 A', '第一拍没有读到后端状态');
});

test('② 终止态停轮询并复位运行标志', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = makeStatus('success', { message: '输入完成' });
  await t.start('你好', 5, false, false);
  await advance(500);

  assert.equal(t.status.value.phase, 'success');
  assert.equal(t.isRunning.value, false);
  const seen = calls;
  await advance(1000);
  assert.equal(calls, seen, '终止态之后仍在轮询');
});

test('③ 取消后不恢复轮询, 状态停在已取消', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = COUNTDOWN();
  await t.start('你好', 5, false, false);
  await advance(200);

  t.cancel();
  assert.equal(t.status.value.phase, 'cancel');
  assert.equal(t.status.value.message, '已取消');
  assert.equal(t.isRunning.value, false);

  // 取消会回读一次真实状态(见 ⑩), 那次读完就该彻底停下
  await settle();
  const seen = calls;
  await advance(1000);
  assert.equal(calls, seen, '取消之后仍在轮询');
});

test('④ 挂载时同步后端: 后端仍在跑则置运行态并恢复轮询', async () => {
  reply = makeStatus('typing', { message: '正在逐字符输入 1 / 2 ...', progress: 50 });
  const t = useTypingTask();
  await settle();

  assert.equal(t.status.value.phase, 'typing');
  assert.equal(t.isRunning.value, true);

  await advance(300);
  assert.ok(calls >= 3, `轮询没有恢复: 只发了 ${calls} 次请求`);
});

test('⑤ 取消期间迟到的响应不得覆盖已取消状态', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = null; // 请求挂起, 由用例决定什么时候放行
  await t.start('你好', 5, false, false);
  await advance(10);
  assert.equal(inflight.length, 1, '应当有一拍正在飞');

  t.cancel();
  inflight.shift()!.resolve(COUNTDOWN());
  await settle();

  assert.equal(t.status.value.phase, 'cancel', '迟到的倒计时盖掉了用户刚点的取消');
  assert.equal(t.status.value.message, '已取消');
  assert.equal(t.status.value.targetWindow, '');
});

test('⑥ 恢复焦点重启轮询不得产生第二条链', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = COUNTDOWN();
  await t.start('你好', 5, false, false);
  await advance(1000); // 稳态: 每 100ms 一拍
  const steady = calls;
  assert.ok(steady >= 5, `稳态请求数偏少: ${steady}`);

  reply = null; // 让下一拍停在半路
  await advance(100);
  assert.equal(inflight.length, 1, '应当有一拍正在飞');

  fire(winListeners, 'focus'); // 恢复可见/焦点: 无条件重启链条
  reply = COUNTDOWN();
  inflight.shift()!.resolve(COUNTDOWN()); // 旧链的响应这时才回来
  await settle();

  const before = calls;
  await advance(1000);
  const perSecond = calls - before;
  assert.ok(perSecond <= 13, `每秒 ${perSecond} 次请求: 旧链没有作废, 两条链同时在跑`);
  assert.equal(t.status.value.phase, 'countdown');
});

test('⑦ 卸载时摘掉全局监听并停表', async () => {
  reply = makeStatus('idle');
  const scope = effectScope();
  let t: ReturnType<typeof useTypingTask> | undefined;
  scope.run(() => {
    t = useTypingTask();
  });
  await settle();

  reply = COUNTDOWN();
  await t!.start('你好', 5, false, false);
  await advance(200);
  assert.equal(winListeners.get('focus')?.size, 1, 'focus 监听没有挂上');
  assert.equal(docListeners.get('visibilitychange')?.size, 1, 'visibilitychange 监听没有挂上');

  scope.stop();
  assert.equal(winListeners.get('focus')?.size ?? 0, 0, 'focus 监听没摘掉');
  assert.equal(docListeners.get('visibilitychange')?.size ?? 0, 0, 'visibilitychange 监听没摘掉');

  const seen = calls;
  await advance(1000);
  assert.equal(calls, seen, '卸载之后定时器还在跑');
});

test('⑧ 空文本在前端就被拦下, 不发 IPC', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  await t.start('', 5, false, false);

  assert.equal(t.status.value.phase, 'error');
  assert.equal(t.status.value.message, '请输入要模拟键入的文本');
  assert.equal(t.isRunning.value, false);
  assert.equal(starts, 0, '空文本不该发起 startTyping');
});

test('⑨ 只含空格/换行的文本照常启动, 不再被 trim() 连带拦掉', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = COUNTDOWN();
  await t.start(' \n ', 5, false, false);

  assert.equal(starts, 1, '空格与换行是合法输入内容, 应当照常发起 startTyping');
  assert.equal(t.status.value.phase, 'countdown');
  assert.equal(t.isRunning.value, true);
});

test('⑩ 任务其实已经打完时点取消, 如实显示已完成而不是"已取消"', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = COUNTDOWN();
  await t.start('你好', 5, false, false);
  await advance(200);

  // 后端已经跑完, 只是界面还没刷到那一拍: 点取消后回读到的应是"输入完成"
  reply = makeStatus('success', { message: '输入完成' });
  t.cancel();
  assert.equal(t.status.value.phase, 'cancel', '本地先给即时反馈');
  await settle();
  assert.equal(t.status.value.phase, 'success', '"已取消"会把已经打完的事实盖掉');
  assert.equal(t.status.value.message, '输入完成');
});

test('⑪ 正常取消(后端仍在倒计时)继续停在"已取消"', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = COUNTDOWN(); // 后端此刻仍是倒计时, 取消会被它接受
  await t.start('你好', 5, false, false);
  await advance(200);

  t.cancel();
  await settle();
  assert.equal(t.status.value.phase, 'cancel');
  assert.equal(t.status.value.message, '已取消');
});

test('⑫ 重启轮询后的第一拍不因残留的终止态而停表', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = COUNTDOWN();
  await t.start('你好', 5, false, false);
  await advance(200);
  assert.equal(t.isRunning.value, true);

  // 恢复焦点会无条件重启链条; 第一拍读到的可能是上一轮残留的终止态
  reply = makeStatus('success', { message: '输入完成' });
  fire(winListeners, 'focus');
  await advance(0);
  assert.equal(t.status.value.phase, 'success', '第一拍要渲染');
  assert.equal(t.isRunning.value, true, '第一拍不许终止链条(会留下不刷新的界面)');

  // 第二拍再读到终止态, 这时才该停
  await advance(200);
  assert.equal(t.isRunning.value, false);
});

test('⑬ 启动还没返回时点了取消, 返回后不再重启轮询', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  startBlocked = true;
  const started = t.start('你好', 5, false, false); // 挂在后端返回上
  await settle();
  assert.equal(t.isRunning.value, true);

  t.cancel(); // 等待期间用户点了取消
  assert.equal(t.isRunning.value, false);

  pendingStart?.('started'); // 后端这时才返回
  await started;
  await settle();
  assert.equal(t.isRunning.value, false, '取消后不该恢复轮询');
  assert.equal(t.status.value.phase, 'cancel');

  const seen = calls;
  await advance(1000);
  assert.equal(calls, seen, '取消之后仍在轮询');
});

test('⑭ 运行中再点启动不会发第二次请求', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = COUNTDOWN();
  await t.start('你好', 5, false, false);
  assert.equal(starts, 1);

  await t.start('再来一次', 5, false, false);
  assert.equal(starts, 1, '运行中不该再发 startTyping(后端会拒, 界面会显示失败)');
  assert.equal(t.status.value.message, '剩余 5 秒 — 请聚焦目标窗口...');
  assert.equal(t.isRunning.value, true);
});

test('⑮ 后端拒绝启动时, 界面显示后端给的原因', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  startError = '已有输入任务在运行中，请先取消或等待完成';
  await t.start('你好', 5, false, false);

  assert.equal(t.status.value.phase, 'error');
  assert.equal(t.status.value.message, startError);
  assert.equal(t.isRunning.value, false, '失败后必须解锁启动键');
});

test('⑯ errMsg 认得后端的两种 reject 形态', () => {
  // 绑定可能以字符串 reject(历史形态), Error 形态也得能读
  assert.equal(
    errMsg('已有输入任务在运行中，请先取消或等待完成'),
    '已有输入任务在运行中，请先取消或等待完成',
  );
  assert.equal(errMsg(new Error('boom')), 'boom');
  assert.equal(errMsg(undefined), '操作失败');
});

test('⑰ 多段启动: 空段在前端被拦下并指出段号, 不发 IPC', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  await t.startQueue(['第一段', '', '第三段'], 5, false, false);

  assert.equal(t.status.value.phase, 'error');
  assert.equal(t.status.value.message, '第 2 段无内容可输入');
  assert.equal(t.isRunning.value, false);
  assert.equal(queueStarts, 0, '空段不该发起 startQueueTyping');
});

test('⑱ 多段启动: 空列表被拦下; 纯空格段是合法内容', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  await t.startQueue([], 5, false, false);
  assert.equal(t.status.value.message, '请输入要模拟键入的文本');
  assert.equal(queueStarts, 0);

  reply = makeStatus('countdown', {
    secondsLeft: 5,
    segmentCount: 1,
    segmentIndex: 0,
    segmentsDone: 0,
  });
  await t.startQueue([' \n '], 5, true, false);
  assert.equal(queueStarts, 1, '纯空格段应当照常发起 startQueueTyping');
  assert.deepEqual(queueArgs, [[' \n '], 5, true, false]);
  assert.equal(t.status.value.segmentCount, 1);
  assert.equal(t.isRunning.value, true);
});

test('⑲ 多段启动后立刻带段信息倒计时, 等待继续期间保持轮询', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = makeStatus('typing', {
    message: '正在逐字符输入 1 / 3 ...',
    progress: 40,
    segmentIndex: 1,
    segmentCount: 3,
    segmentsDone: 0,
  });
  await t.startQueue(['甲', '乙', '丙'], 4, false, true);
  assert.equal(t.status.value.phase, 'countdown');
  assert.equal(t.status.value.secondsLeft, 4);
  assert.equal(t.status.value.segmentIndex, 0);
  assert.equal(t.status.value.segmentCount, 3);
  assert.equal(t.status.value.segmentsDone, 0);
  assert.equal(t.isRunning.value, true);
  assert.deepEqual(queueArgs, [['甲', '乙', '丙'], 4, false, true]);

  await advance(10);
  assert.equal(t.status.value.phase, 'typing');
  assert.equal(t.status.value.segmentIndex, 1);

  reply = makeStatus('waiting', {
    message: '第 1 段输入完成，请点击下一个输入框后按 Ctrl+Alt+Enter 继续',
    segmentIndex: 2,
    segmentCount: 3,
    segmentsDone: 1,
  });
  await advance(200);
  assert.equal(t.status.value.phase, 'waiting');
  assert.equal(t.status.value.segmentsDone, 1);
  assert.equal(t.isRunning.value, true, '等待继续不是终止态');

  const seen = calls;
  await advance(500);
  assert.ok(calls > seen, '等待继续期间仍在轮询, 否则快捷键继续后界面不会更新');
});

test('⑳ 继续下一段: 不乐观改状态, 后端进入下一段后由轮询呈现', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  const waiting = makeStatus('waiting', {
    message: '第 1 段输入完成，请点击下一个输入框后按 Ctrl+Alt+Enter 继续',
    segmentIndex: 2,
    segmentCount: 3,
    segmentsDone: 1,
  });
  reply = waiting;
  await t.startQueue(['甲', '乙', '丙'], 4, false, false);
  await advance(10);
  assert.equal(t.status.value.phase, 'waiting');

  reply = makeStatus('typing', {
    message: '正在逐字符输入 2 / 3 ...',
    progress: 10,
    segmentIndex: 2,
    segmentCount: 3,
    segmentsDone: 1,
  });
  await t.continueQueue();
  assert.equal(continues, 1);
  assert.equal(t.status.value.phase, 'waiting', '不等后端结果就改成输入中会造成状态回跳');

  await advance(200);
  assert.equal(t.status.value.phase, 'typing');
  assert.equal(t.status.value.segmentIndex, 2);

  reply = makeStatus('success', {
    message: '输入完成',
    progress: 100,
    segmentIndex: 3,
    segmentCount: 3,
    segmentsDone: 3,
  });
  await advance(300);
  assert.equal(t.status.value.phase, 'success');
  assert.equal(t.status.value.segmentsDone, 3);
  assert.equal(t.isRunning.value, false);
});

test('㉑ 未运行时继续请求不发 IPC; 迟到继续的良性竞态不覆盖状态, 真错误才停表', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  await t.continueQueue();
  assert.equal(continues, 0, '空闲时不该发 continueTyping');

  reply = makeStatus('waiting', {
    message: '等待继续',
    segmentIndex: 2,
    segmentCount: 2,
    segmentsDone: 1,
  });
  await t.startQueue(['甲', '乙'], 3, false, false);
  await advance(10);
  assert.equal(t.isRunning.value, true);

  // 按钮/热键竞态: 另一条路径已放行, 这条迟到的继续请求被后端拒绝。任务
  // 并没有失败, 仍应保持 waiting + 轮询。
  continueError = '当前没有等待继续的多段输入';
  await t.continueQueue();
  assert.equal(continues, 1);
  assert.equal(t.isRunning.value, true);
  assert.equal(t.status.value.phase, 'waiting');
  const benignSeen = calls;
  await advance(150);
  assert.ok(calls > benignSeen, '继续竞态后仍应继续轮询真实终态');

  // 真正的 IPC/绑定错误仍要停表并显示原因。
  continueError = 'IPC 连接已断开';
  await t.continueQueue();
  assert.equal(t.status.value.phase, 'error');
  assert.equal(t.status.value.message, continueError);
  assert.equal(t.isRunning.value, false);
  assert.equal(t.status.value.segmentCount, 2, '出错后仍保留段进度, 方便定位卡在哪一段');

  const seen = calls;
  await advance(500);
  assert.equal(calls, seen, '继续真正失败后应停止轮询');
});

test('㉒ 启动时后端已是 waiting: 恢复运行态并继续轮询', async () => {
  reply = makeStatus('waiting', {
    message: '等待继续',
    segmentIndex: 2,
    segmentCount: 2,
    segmentsDone: 1,
  });
  const t = useTypingTask();
  await settle();

  assert.equal(t.status.value.phase, 'waiting');
  assert.equal(t.isRunning.value, true);
  const seen = calls;
  await advance(300);
  assert.ok(calls > seen, 'waiting 状态下恢复页面后没有继续轮询');
});

test('㉓ 等待继续时取消: 回读后端 cancel 状态并保留段进度', async () => {
  reply = makeStatus('idle');
  const t = useTypingTask();
  await settle();

  reply = makeStatus('waiting', {
    message: '等待继续',
    segmentIndex: 2,
    segmentCount: 3,
    segmentsDone: 1,
  });
  await t.startQueue(['甲', '乙', '丙'], 3, false, false);
  await advance(10);

  reply = makeStatus('cancel', {
    message: '已取消',
    segmentIndex: 2,
    segmentCount: 3,
    segmentsDone: 1,
  });
  t.cancel();
  await settle();
  assert.equal(t.status.value.phase, 'cancel');
  assert.equal(t.status.value.segmentCount, 3);
  assert.equal(t.status.value.segmentsDone, 1);
  assert.equal(t.isRunning.value, false);
});
