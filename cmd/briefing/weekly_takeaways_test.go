package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"briefing-v3/internal/publish"
	"briefing-v3/internal/render"
	"briefing-v3/internal/store"
)

func TestDailyTakeawaysHeadingAcrossChannels(t *testing.T) {
	issue := &store.Issue{Title: "日报"}
	insight := &store.IssueInsight{OurMD: "1. 验证未授权写入会被拒绝。"}
	slack, err := render.BuildSlackPayload(&publish.RenderedIssue{Issue: issue, Insight: insight})
	if err != nil {
		t.Fatal(err)
	}
	feishu, err := json.Marshal(buildDailyFeishuCardSnapshot(insight, "", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	for channel, output := range map[string]string{
		"site":   render.RenderMarkdown(issue, nil, insight, nil),
		"Slack":  string(slack),
		"Feishu": string(feishu),
	} {
		if !strings.Contains(output, "给程序员的启发") || !strings.Contains(output, "验证未授权写入会被拒绝") {
			t.Errorf("%s daily output is missing the programmer takeaways heading or body", channel)
		}
	}
}

func TestWeeklyTakeawaysHeadingAcrossChannels(t *testing.T) {
	weekly := &store.WeeklyIssue{Year: 2026, Week: 48, TakeawaysMD: "1. 为只读和写入工具分别编写测试。"}
	path, err := render.WriteWeeklyPost(t.TempDir(), weekly, nil)
	if err != nil {
		t.Fatal(err)
	}
	post, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(post), "## 给程序员的启发\n") {
		t.Fatal("weekly site post is missing the programmer takeaways heading")
	}

	for channel, payload := range map[string]map[string]any{
		"Slack":  buildWeeklySlackBlocks(weekly, nil, ""),
		"Feishu": buildWeeklyFeishuCardSnapshot(weekly, ""),
	} {
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "给程序员的启发") {
			t.Errorf("%s weekly card is missing the programmer takeaways heading", channel)
		}
	}
}
