import assert from 'node:assert/strict';
import test from 'node:test';

// 最小 DOM 与定时器桩: useTheme 在模块加载时就会读取 document.documentElement.classList
const classes = new Set<string>();
const timers = new Map<number, { fn: () => void; ms: number }>();
let nextTimerId = 1;
let storageThrow = false;
const storage = new Map<string, string>();

(globalThis as unknown as Record<string, unknown>).document = {
  createElement: () => ({}),
  documentElement: {
    classList: {
      contains: (c: string) => classes.has(c),
      add: (c: string) => {
        classes.add(c);
      },
      remove: (c: string) => {
        classes.delete(c);
      },
      toggle: (c: string, force?: boolean) => {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c);
          else classes.add(c);
        } else if (force) {
          classes.add(c);
        } else {
          classes.delete(c);
        }
      },
    },
  },
};

(globalThis as unknown as Record<string, unknown>).window = {
  setTimeout: (fn: () => void, ms: number) => {
    const id = nextTimerId++;
    timers.set(id, { fn, ms });
    return id;
  },
  clearTimeout: (id: number) => {
    timers.delete(id);
  },
};

(globalThis as unknown as Record<string, unknown>).localStorage = {
  setItem: (k: string, v: string) => {
    if (storageThrow) throw new Error('SecurityError');
    storage.set(k, v);
  },
};

const { useTheme } = await import('../src/composables/useTheme');

test('① 切换明暗主题同步 .dark 类与 localStorage, 300ms 后摘除 theme-fade', () => {
  const { theme, toggle } = useTheme();
  assert.equal(theme.value, 'light');

  toggle();
  assert.equal(theme.value, 'dark');
  assert.equal(classes.has('dark'), true);
  assert.equal(classes.has('theme-fade'), true);
  assert.equal(storage.get('type-theme'), 'dark');
  assert.equal(timers.size, 1);

  // 触发过渡定时器
  for (const [id, entry] of [...timers.entries()]) {
    assert.equal(entry.ms, 300);
    timers.delete(id);
    entry.fn();
  }
  assert.equal(classes.has('theme-fade'), false);
});

test('② 连续快速切换时重置过渡定时器, 不提前摘除 theme-fade', () => {
  const { theme, toggle } = useTheme();
  toggle(); // dark -> light
  assert.equal(timers.size, 1);
  const firstId = [...timers.keys()][0];

  toggle(); // light -> dark
  assert.equal(timers.has(firstId), false);
  assert.equal(timers.size, 1);
  assert.equal(theme.value, 'dark');
});

test('③ about:blank 下 localStorage 抛 SecurityError 时不崩溃且仍完成切换', () => {
  storageThrow = true;
  try {
    const { theme, toggle } = useTheme();
    const before = theme.value;
    assert.doesNotThrow(() => toggle());
    assert.notEqual(theme.value, before);
  } finally {
    storageThrow = false;
  }
});
