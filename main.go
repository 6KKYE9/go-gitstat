// go-gitstat 统计 git 仓库的提交情况：谁提交得多、什么时段在写、
// 最近的活跃趋势。靠解析 git log 的输出实现，不碰 .git 内部格式。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Commit 是一条提交记录。
type Commit struct {
	Hash    string
	Author  string
	Email   string
	When    time.Time
	Subject string
	Added   int
	Deleted int
}

// 用一个不太可能出现在提交信息里的分隔符，避免作者名带 | 之类的字符时切错。
const sep = "\x1f"

// logFormat 是喂给 git log --pretty 的格式串。
var logFormat = strings.Join([]string{"%H", "%an", "%ae", "%at", "%s"}, sep)

// parseLog 解析 git log 的输出。带 --numstat 时每条提交后面跟着若干
// "增加\t删除\t文件名" 行，用空行分隔各条提交。
func parseLog(text string) ([]Commit, error) {
	var out []Commit
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var cur *Commit
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.Contains(line, sep) {
			// 遇到新的提交头，先把上一条收进结果
			flush()
			parts := strings.Split(line, sep)
			if len(parts) < 5 {
				return nil, fmt.Errorf("提交头字段不全: %q", line)
			}
			ts, err := strconv.ParseInt(parts[3], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("时间戳解析失败 %q: %w", parts[3], err)
			}
			cur = &Commit{
				Hash:    parts[0],
				Author:  parts[1],
				Email:   parts[2],
				When:    time.Unix(ts, 0),
				Subject: strings.Join(parts[4:], sep),
			}
			continue
		}
		// numstat 行，二进制文件的增删会是 "-"，跳过即可
		if cur == nil {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 3 {
			continue
		}
		if a, err := strconv.Atoi(f[0]); err == nil {
			cur.Added += a
		}
		if d, err := strconv.Atoi(f[1]); err == nil {
			cur.Deleted += d
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	flush()
	return out, nil
}

// AuthorStat 是按作者聚合后的结果。
type AuthorStat struct {
	Author  string
	Commits int
	Added   int
	Deleted int
	First   time.Time
	Last    time.Time
}

// byAuthor 按作者名聚合。返回结果按提交数降序，数量相同按名字排，保证输出稳定。
func byAuthor(cs []Commit) []AuthorStat {
	m := map[string]*AuthorStat{}
	for _, c := range cs {
		s, ok := m[c.Author]
		if !ok {
			s = &AuthorStat{Author: c.Author, First: c.When, Last: c.When}
			m[c.Author] = s
		}
		s.Commits++
		s.Added += c.Added
		s.Deleted += c.Deleted
		if c.When.Before(s.First) {
			s.First = c.When
		}
		if c.When.After(s.Last) {
			s.Last = c.When
		}
	}
	out := make([]AuthorStat, 0, len(m))
	for _, s := range m {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Commits != out[j].Commits {
			return out[i].Commits > out[j].Commits
		}
		return out[i].Author < out[j].Author
	})
	return out
}

// byHour 统计一天 24 小时各时段的提交数。
func byHour(cs []Commit) [24]int {
	var h [24]int
	for _, c := range cs {
		h[c.When.Hour()]++
	}
	return h
}

// byWeekday 统计一周各天的提交数，下标 0 是周日，和 time.Weekday 对齐。
func byWeekday(cs []Commit) [7]int {
	var d [7]int
	for _, c := range cs {
		d[int(c.When.Weekday())]++
	}
	return d
}

// DayCount 是某一天的提交数。
type DayCount struct {
	Day   string
	Count int
}

// byDay 按日期聚合，结果按日期升序。
func byDay(cs []Commit) []DayCount {
	m := map[string]int{}
	for _, c := range cs {
		m[c.When.Format("2006-01-02")]++
	}
	out := make([]DayCount, 0, len(m))
	for d, n := range m {
		out = append(out, DayCount{d, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out
}

// bar 画一个宽度不超过 width 的横条，max 为 0 时返回空串避免除零。
func bar(n, max, width int) string {
	if max <= 0 || n <= 0 {
		return ""
	}
	l := n * width / max
	if l < 1 {
		l = 1
	}
	return strings.Repeat("#", l)
}

// runGitLog 调 git log 拿原始输出。dir 为空表示当前目录。
func runGitLog(dir string, since string, limit int) (string, error) {
	args := []string{"log", "--no-merges", "--numstat", "--pretty=format:" + logFormat}
	if since != "" {
		args = append(args, "--since="+since)
	}
	if limit > 0 {
		args = append(args, "-n", strconv.Itoa(limit))
	}
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var errBuf strings.Builder
	cmd.Stderr = &errBuf
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("执行 git log 失败: %s", msg)
	}
	return string(out), nil
}

func printAuthors(cs []Commit, top int) {
	stats := byAuthor(cs)
	if len(stats) == 0 {
		fmt.Println("没有提交记录")
		return
	}
	if top > 0 && len(stats) > top {
		stats = stats[:top]
	}
	max := stats[0].Commits
	fmt.Printf("%-22s %6s %8s %8s  %s\n", "作者", "提交", "增加", "删除", "分布")
	for _, s := range stats {
		name := s.Author
		if len([]rune(name)) > 20 {
			name = string([]rune(name)[:19]) + "…"
		}
		fmt.Printf("%-22s %6d %8d %8d  %s\n",
			name, s.Commits, s.Added, s.Deleted, bar(s.Commits, max, 30))
	}
}

func printHours(cs []Commit) {
	h := byHour(cs)
	max := 0
	for _, n := range h {
		if n > max {
			max = n
		}
	}
	fmt.Println("按小时分布：")
	for i, n := range h {
		fmt.Printf("  %02d 时 %5d  %s\n", i, n, bar(n, max, 40))
	}
}

func printWeekdays(cs []Commit) {
	names := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	d := byWeekday(cs)
	max := 0
	for _, n := range d {
		if n > max {
			max = n
		}
	}
	fmt.Println("按星期分布：")
	for i, n := range d {
		fmt.Printf("  %s %5d  %s\n", names[i], n, bar(n, max, 40))
	}
}

func printDays(cs []Commit, top int) {
	days := byDay(cs)
	if len(days) == 0 {
		fmt.Println("没有提交记录")
		return
	}
	// 只看最近的若干天
	if top > 0 && len(days) > top {
		days = days[len(days)-top:]
	}
	max := 0
	for _, d := range days {
		if d.Count > max {
			max = d.Count
		}
	}
	fmt.Println("按日期分布：")
	for _, d := range days {
		fmt.Printf("  %s %5d  %s\n", d.Day, d.Count, bar(d.Count, max, 40))
	}
}

func printSummary(cs []Commit) {
	if len(cs) == 0 {
		fmt.Println("没有提交记录")
		return
	}
	added, deleted := 0, 0
	first, last := cs[0].When, cs[0].When
	for _, c := range cs {
		added += c.Added
		deleted += c.Deleted
		if c.When.Before(first) {
			first = c.When
		}
		if c.When.After(last) {
			last = c.When
		}
	}
	days := int(last.Sub(first).Hours()/24) + 1
	fmt.Printf("提交总数   %d\n", len(cs))
	fmt.Printf("参与作者   %d\n", len(byAuthor(cs)))
	fmt.Printf("新增行数   %d\n", added)
	fmt.Printf("删除行数   %d\n", deleted)
	fmt.Printf("净增行数   %d\n", added-deleted)
	fmt.Printf("时间跨度   %s ~ %s（%d 天）\n",
		first.Format("2006-01-02"), last.Format("2006-01-02"), days)
	if days > 0 {
		fmt.Printf("日均提交   %.2f\n", float64(len(cs))/float64(days))
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `用法: go-gitstat [选项] [子命令]

子命令:
  summary   总览（默认）
  author    按作者统计
  hour      按小时分布
  weekday   按星期分布
  day       按日期分布

选项:
  -C <目录>   指定仓库目录，默认当前目录
  -since <s>  只看这个时间之后的提交，如 "1 month ago"
  -n <N>      最多取 N 条提交
  -top <N>    列表最多显示 N 项，默认 10`)
}

func main() {
	dir := flag.String("C", "", "仓库目录，默认当前目录")
	since := flag.String("since", "", "只统计该时间之后的提交，如 \"1 month ago\"")
	limit := flag.Int("n", 0, "最多取 N 条提交，0 表示不限")
	top := flag.Int("top", 10, "列表最多显示 N 项")
	flag.Usage = usage
	flag.Parse()

	sub := "summary"
	if flag.NArg() > 0 {
		sub = flag.Arg(0)
	}
	if sub == "help" || sub == "-h" || sub == "--help" {
		usage()
		return
	}

	raw, err := runGitLog(*dir, *since, *limit)
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
	commits, err := parseLog(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "解析失败:", err)
		os.Exit(1)
	}

	switch sub {
	case "summary":
		printSummary(commits)
	case "author":
		printAuthors(commits, *top)
	case "hour":
		printHours(commits)
	case "weekday":
		printWeekdays(commits)
	case "day":
		printDays(commits, *top)
	default:
		fmt.Fprintf(os.Stderr, "不认识的子命令: %s\n\n", sub)
		usage()
		os.Exit(2)
	}
}
