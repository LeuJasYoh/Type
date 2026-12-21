package main

import "testing"

func TestExtractAndFuncKey(t *testing.T) {
	const src = `package demo

type svc struct{}
type box[T any] struct{}

func plain() int { return 1 }
func (s *svc) Run() { _ = s }
func (b box[int]) Size() int { return 0 }
`
	got, err := extract(src)
	if err != nil {
		t.Fatalf("extract 失败: %v", err)
	}
	for _, k := range []string{"plain", "svc.Run", "box.Size"} {
		if _, ok := got[k]; !ok {
			t.Errorf("缺少函数键 %q, got keys = %v", k, got)
		}
	}
}

func TestNormalizeIgnoresLayoutButPreservesStringSpaces(t *testing.T) {
	a, err := normalize(`{ return "hello world" }`)
	if err != nil {
		t.Fatalf("normalize a 失败: %v", err)
	}
	b, err := normalize("{\n\treturn   \"hello world\"\n}")
	if err != nil {
		t.Fatalf("normalize b 失败: %v", err)
	}
	if a != b {
		t.Errorf("仅空白/换行不同应当归一化一致:\n%s\nvs\n%s", a, b)
	}

	c, err := normalize(`{ return "helloworld" }`)
	if err != nil {
		t.Fatalf("normalize c 失败: %v", err)
	}
	if a == c {
		t.Error("字符串字面量内的空格差异不应被抹掉")
	}
}
