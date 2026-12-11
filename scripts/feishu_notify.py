#!/usr/bin/env python3
"""Send a report to the Feishu group only once its public page is ready."""
import json, urllib.request, re, os, sys
from datetime import date
from pathlib import Path
from site_ready import ReportNotReady, wait_for_report

WEBHOOK = os.environ.get("FEISHU_WEBHOOK", "")
SITE_URL = "https://zhuxinfei.github.io/ai-daily-site"
FILE = Path(sys.argv[1]) if len(sys.argv) > 1 else None

if not WEBHOOK:
    sys.exit("FEISHU_WEBHOOK is not configured")
if FILE is None or not FILE.is_file():
    sys.exit("A generated site report is required")

content = FILE.read_text(encoding="utf-8")
frontmatter = content.split("---\n", 2)
title_match = re.search(r'^title:[ \t]*("[^\n]*")$', frontmatter[1], re.MULTILINE) if len(frontmatter) == 3 and not frontmatter[0] else None
if not title_match:
    sys.exit("The report is missing its site title")
title = json.loads(title_match[1])
week = re.fullmatch(r"(\d{4})-W(\d{2})", FILE.stem)
if week:
    date.fromisocalendar(int(week[1]), int(week[2]), 1)
    detail_url = f"{SITE_URL}/blog/weekly/{FILE.stem.lower()}/"
    report_name = "周报"
else:
    published = date.fromisoformat(FILE.stem)
    detail_url = f"{SITE_URL}/{published:%Y/%Y-%m/%Y-%m-%d}/"
    report_name = "日报"

# Extract sections
def extract_section(text, header):
    lines = text.split('\n')
    in_section = False
    result = []
    for line in lines:
        if header in line and line.strip().startswith('#'):
            in_section = True
            continue
        if in_section:
            if line.strip().startswith('###') or line.strip().startswith('---'):
                break
            if line.strip().startswith('> 本周周报'):
                break
            result.append(line)
    return '\n'.join(result).strip()

summary = "" if week else extract_section(content, "今日摘要")
insight = "" if week else extract_section(content, "行业洞察")
takeaways = extract_section(content, "给程序员的启发") or extract_section(content, "对我们的启发")

# Clean markdown for Feishu card
def clean_for_feishu(text):
    # Remove code fences
    text = re.sub(r'```[a-z]*\n?', '', text)
    text = re.sub(r'\n```', '', text)
    # Keep bold markers for Feishu lark_md
    # Strip trailing spaces but keep intentional line breaks
    text = re.sub(r'  \n', '\n\n', text)  # double-space newlines -> paragraph break
    # Remove image references
    text = re.sub(r'!\[.*?\]\(.*?\)', '', text)
    # Remove link syntax but keep text: [text](url) -> text
    text = re.sub(r'\[([^\]]+)\]\([^)]+\)', r'\1', text)
    # Remove single # headers
    text = re.sub(r'^#+\s+.*$', '', text, flags=re.MULTILINE)
    # Remove "本周周报" line
    text = re.sub(r'> 本周周报.*$', '', text)
    # Collapse 3+ newlines to 2
    text = re.sub(r'\n{3,}', '\n\n', text)
    return text.strip()

summary = clean_for_feishu(summary)
insight = clean_for_feishu(insight)
takeaways = clean_for_feishu(takeaways)

# Build Feishu card elements
elements = []

if summary:
    elements.append({
        "tag": "div",
        "text": {"tag": "lark_md", "content": f"**📋 今日摘要**\n{summary[:600]}"}
    })
    elements.append({"tag": "hr"})

if insight:
    elements.append({
        "tag": "div",
        "text": {"tag": "lark_md", "content": f"**📊 行业洞察**\n{insight[:1000]}"}
    })
    elements.append({"tag": "hr"})

if takeaways:
    elements.append({
        "tag": "div",
        "text": {"tag": "lark_md", "content": f"**💭 给程序员的启发**\n{takeaways[:1000]}"}
    })
    elements.append({"tag": "hr"})

elements.append({
    "tag": "note",
    "elements": [
        {"tag": "lark_md", "content": f"🔗 [查看完整{report_name}]({detail_url})"}
    ]
})

card = {
    "msg_type": "interactive",
    "card": {
        "config": {"wide_screen_mode": True},
        "header": {
            "title": {"tag": "plain_text", "content": f"📰 {title}"},
            "template": "blue"
        },
        "elements": elements
    }
}

try:
    wait_for_report(detail_url, title, content, cover_path=f"/images/cards/{FILE.stem}/header.png")
except ReportNotReady as err:
    sys.exit(f"Site not ready; Feishu notification not sent: {err}")

req = urllib.request.Request(WEBHOOK, data=json.dumps(card).encode(),
    headers={"Content-Type": "application/json"})
with urllib.request.urlopen(req, timeout=10) as resp:
    result = json.load(resp)
print(f"Feishu: code={result.get('code')}")
if result.get("code") != 0:
    sys.exit(1)
