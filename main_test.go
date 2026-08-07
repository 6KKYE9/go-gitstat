package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// 拼一条 git log 输出，方便各用例复用
func logLine(hash, author, email string, ts int64, subject string) string {
	return strings.Join([]string{hash, author, email, fmt.Sprint(ts), subject}, sep)
}

func TestParseLogBasic(t *testing.T) {
	raw := logLine("aaa", "张三", "z@a.com", 1700000000, "修个 bug") + "\n" +
		"10\t2\tmain.go\n" +
		"3\t0\tREADME.md\n" +
		"\n" +
		logLine("bbb", "李四", "l@a.com", 1700003600, "加功能") + "\n" +
		"5\t1\tutil.go\n"

	cs, err := parseLog(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("应解析出 2 条提交，实际 %d", len(cs))
	}
	if cs[0].Author != "张三" || cs[0].Added != 13 || cs[0].Deleted != 2 {
		t.Fatalf("第一条解析错: %+v", cs[0])
	}
	if cs[1].Author != "李四" || cs[1].Added != 5 || cs[1].Deleted != 1 {
		t.Fatalf("第二条解析错: %+v", cs[1])
	}
}

// 二进制文件的增删是 "-"，不能让 Atoi 的失败污染统计
func TestParseLogBinaryFile(t *testing.T) {
	raw := logLine("aaa", "张三", "z@a.com", 1700000000, "加图片") + "\n" +
		"-\t-\timg.png\n" +
		"4\t1\tmain.go\n"
	cs, err := parseLog(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("应为 1 条，实际 %d", len(cs))
	}
	if cs[0].Added != 4 || cs[0].Deleted != 1 {
		t.Fatalf("二进制行应被跳过，实际 +%d -%d", cs[0].Added, cs[0].Deleted)
	}
}

// 提交信息里带 | 或制表符时不能把字段切错
func TestParseLogSubjectWithSpecialChars(t *testing.T) {
	raw := logLine("aaa", "张三", "z@a.com", 1700000000, "fix: a|b 和 c\td") + "\n"
	cs, err := parseLog(raw)
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].Subject != "fix: a|b 和 c\td" {
		t.Fatalf("提交信息被切坏了: %q", cs[0].Subject)
	}
}

func TestParseLogEmpty(t *testing.T) {
	cs, err := parseLog("")
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 0 {
		t.Fatalf("空输入应得到 0 条，实际 %d", len(cs))
	}
}

func TestParseLogBadTimestamp(t *testing.T) {
	raw := strings.Join([]string{"aaa", "张三", "z@a.com", "不是数字", "标题"}, sep) + "\n"
	if _, err := parseLog(raw); err == nil {
		t.Fatal("时间戳非法应报错")
	}
}

func mk(author string, ts int64, add, del int) Commit {
	return Commit{Author: author, When: time.Unix(ts, 0), Added: add, Deleted: del}
}

func TestByAuthorSorting(t *testing.T) {
	cs := []Commit{
		mk("bob", 100, 1, 0),
		mk("alice", 200, 2, 1),
		mk("alice", 300, 3, 1),
		mk("carol", 400, 1, 0),
	}
	got := byAuthor(cs)
	if got[0].Author != "alice" || got[0].Commits != 2 {
		t.Fatalf("提交最多的应排第一: %+v", got[0])
	}
	if got[0].Added != 5 || got[0].Deleted != 2 {
		t.Fatalf("增删没累加对: %+v", got[0])
	}
	// bob 和 carol 都是 1 条，按名字排 bob 在前，保证输出稳定
	if got[1].Author != "bob" || got[2].Author != "carol" {
		t.Fatalf("并列时应按名字排序: %v %v", got[1].Author, got[2].Author)
	}
}

func TestByAuthorFirstLast(t *testing.T) {
	cs := []Commit{
		mk("alice", 300, 0, 0),
		mk("alice", 100, 0, 0),
		mk("alice", 200, 0, 0),
	}
	got := byAuthor(cs)
	if !got[0].First.Equal(time.Unix(100, 0)) {
		t.Fatalf("First 应是最早那条: %v", got[0].First)
	}
	if !got[0].Last.Equal(time.Unix(300, 0)) {
		t.Fatalf("Last 应是最晚那条: %v", got[0].Last)
	}
}

func TestByHourAndWeekday(t *testing.T) {
	d := time.Date(2026, 3, 4, 15, 30, 0, 0, time.Local) // 周三 15 点
	cs := []Commit{{When: d}, {When: d.Add(time.Hour)}}
	h := byHour(cs)
	if h[15] != 1 || h[16] != 1 {
		t.Fatalf("小时分布不对: 15时=%d 16时=%d", h[15], h[16])
	}
	w := byWeekday(cs)
	if w[int(time.Wednesday)] != 2 {
		t.Fatalf("周三应有 2 条，实际 %d", w[int(time.Wednesday)])
	}
}

func TestByDaySorted(t *testing.T) {
	cs := []Commit{
		{When: time.Date(2026, 3, 5, 1, 0, 0, 0, time.Local)},
		{When: time.Date(2026, 3, 3, 1, 0, 0, 0, time.Local)},
		{When: time.Date(2026, 3, 3, 9, 0, 0, 0, time.Local)},
	}
	got := byDay(cs)
	if len(got) != 2 {
		t.Fatalf("应聚合成 2 天，实际 %d", len(got))
	}
	if got[0].Day != "2026-03-03" || got[0].Count != 2 {
		t.Fatalf("首日应为 03-03 共 2 条: %+v", got[0])
	}
	if got[1].Day != "2026-03-05" {
		t.Fatalf("日期应升序: %+v", got[1])
	}
}

func TestBar(t *testing.T) {
	if bar(5, 10, 10) != "#####" {
		t.Fatalf("横条长度不对: %q", bar(5, 10, 10))
	}
	// max 为 0 不能除零崩掉
	if bar(0, 0, 10) != "" {
		t.Fatal("max 为 0 时应返回空串")
	}
	// 非零但很小的值至少画一格，不然看起来像没有
	if bar(1, 1000, 10) != "#" {
		t.Fatalf("极小值应至少一格: %q", bar(1, 1000, 10))
	}
}
