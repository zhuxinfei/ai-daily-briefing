import io
import json
import os
import runpy
import sys
import tempfile
import unittest
from email.message import Message
from pathlib import Path
from unittest.mock import patch

import site_ready

BASE = "https://example.test/site/"
TITLE = "AI资讯日报 2026/11/30"
MARKDOWN = f'---\ntitle: "{TITLE}"\n---\n\n### 行业洞察\n\n报告正文。\n'


class Response(io.BytesIO):
    status = 200

    def __init__(self, url, body, content_type):
        super().__init__(body.encode())
        self.url = url
        self.headers = Message()
        self.headers["Content-Type"] = content_type

    def geturl(self):
        return self.url


class SiteReadyTest(unittest.TestCase):
    def check(self, main, pages=None):
        routes = {BASE: (main, "text/html")} | (pages or {})
        requested = []

        class Opener:
            def open(self, req, timeout):
                requested.append(req.full_url)
                if req.full_url not in routes:
                    raise OSError("404")
                return Response(req.full_url, *routes[req.full_url])

        site_ready.check_report(Opener(), BASE, TITLE, MARKDOWN, site_ready.time.monotonic() + 1)
        return requested

    def test_rendered_report_and_first_party_links(self):
        main = f'<main><h1>{TITLE}</h1><h3>行业洞察</h3><p>报告正文。</p><a href="weekly/">周报</a><img src="hero.png"><a href="https://example.org/external">来源</a></main>'
        self.assertCountEqual(self.check(main, {
            BASE + "weekly/": ("<main><h1>第48周 AI周报</h1><p>有正文。</p></main>", "text/html"),
            BASE + "hero.png": ("image bytes", "image/png"),
        }), [BASE, BASE + "weekly/", BASE + "hero.png"])
        with self.assertRaisesRegex(site_ready.ReportNotReady, "placeholder"):
            self.check(main, {
                BASE + "weekly/": ("<main><h1>周报尚未发布</h1><p>稍后查看。</p></main>", "text/html"),
                BASE + "hero.png": ("image bytes", "image/png"),
            })
        with self.assertRaises(OSError):
            self.check(main)

    def test_wrong_report_or_missing_sections(self):
        for html in ('<main><h1>昨天的日报</h1><p>正文。</p></main>', f'<main><h1>{TITLE}</h1><p>正文。</p></main>'):
            with self.subTest(html=html), self.assertRaises(site_ready.ReportNotReady):
                self.check(html)

    def test_notification_refuses_to_post_when_site_is_not_ready(self):
        with tempfile.TemporaryDirectory() as directory:
            report = Path(directory) / "2026-11-30.md"
            report.write_text(MARKDOWN, encoding="utf-8")
            with patch.dict(os.environ, {"FEISHU_WEBHOOK": "https://example.test/fake"}), patch.object(sys, "argv", ["feishu_notify.py", str(report)]):
                notifier = Path(__file__).with_name("feishu_notify.py")
                with patch("site_ready.wait_for_report", side_effect=site_ready.ReportNotReady("404")), patch("urllib.request.urlopen") as post:
                    with self.assertRaisesRegex(SystemExit, "notification not sent"):
                        runpy.run_path(str(notifier), run_name="__main__")
                    post.assert_not_called()
                with patch("site_ready.wait_for_report") as ready, patch("urllib.request.urlopen", return_value=io.BytesIO(b'{"code":0}')) as post:
                    runpy.run_path(str(notifier), run_name="__main__")
                    ready.assert_called_once()
                    self.assertIn("查看完整日报", json.dumps(json.loads(post.call_args.args[0].data), ensure_ascii=False))


if __name__ == "__main__":
    unittest.main()
