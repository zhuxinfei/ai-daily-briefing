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
DATE = "2026-11-30"
TITLE = "AI资讯日报 2026/11/30"
COVER = f"/images/cards/{DATE}/header.png"
MARKDOWN = f'---\ntitle: "{TITLE}"\n---\n\n### 行业洞察\n\n报告正文。\n'
COVER_MARKDOWN = MARKDOWN + f"\n![封面](/site{COVER})\n"


def rendered(resources=""):
    return f"<main><h1>{TITLE}</h1><h3>行业洞察</h3><p>报告正文。</p>{resources}</main>"


class Response(io.BytesIO):
    status = 200

    def __init__(self, url, body, content_type):
        super().__init__(body.encode())
        self.url = url
        self.headers = Message()
        self.headers["Content-Type"] = content_type

    def geturl(self):
        return self.url


class Opener:
    def __init__(self, routes):
        self.routes = routes
        self.requested = []

    def open(self, req, timeout):
        url = req.full_url
        self.requested.append(url)
        if url not in self.routes:
            raise OSError("404: " + url)
        return Response(url, *self.routes[url])


class SiteReadyTest(unittest.TestCase):
    def check(self, main, pages=None, *, content=MARKDOWN):
        opener = Opener({BASE: (main, "text/html")} | (pages or {}))
        site_ready.check_report(opener, BASE, TITLE, content, site_ready.time.monotonic() + 1, cover_path=COVER)
        return opener.requested

    def test_placeholder_report_is_not_ready(self):
        with self.assertRaisesRegex(site_ready.ReportNotReady, "placeholder"):
            self.check("<main><h1>日报尚未发布</h1><p>稍后查看。</p></main>")

    def test_wrong_report_or_missing_sections(self):
        for html in ('<main><h1>昨天的日报</h1><p>正文。</p></main>', f'<main><h1>{TITLE}</h1><p>正文。</p></main>'):
            with self.subTest(html=html), self.assertRaises(site_ready.ReportNotReady):
                self.check(html)

    def test_daily_checks_only_the_matching_same_origin_cover(self):
        main = rendered(
            f'<a href="weekly/">周报</a><img src="other.png">'
            f'<img src="/site/images/cards/2026-11-29/header.png">'
            f'<img src="https://example.org{COVER}"><img src="/site{COVER}">'
        )
        self.assertEqual(self.check(main, {
            BASE.rstrip("/") + COVER: ("image bytes", "image/png"),
        }, content=COVER_MARKDOWN), [BASE, BASE.rstrip("/") + COVER])

    def test_daily_declared_cover_requires_a_matching_same_origin_image(self):
        for resources in ("", f'<img src="https://example.org{COVER}">', f'<a href="/site{COVER}">封面</a>'):
            with self.subTest(resources=resources), self.assertRaises(site_ready.ReportNotReady):
                self.check(rendered(resources), content=COVER_MARKDOWN)

    def test_text_only_daily_ignores_other_resources(self):
        main = rendered('<a href="weekly/">周报</a><img src="other.png">')
        opener = Opener({BASE: (main, "text/html")})
        with patch("urllib.request.build_opener", return_value=opener):
            site_ready.wait_for_report(BASE, TITLE, MARKDOWN, timeout=1, cover_path=COVER)
        self.assertEqual(opener.requested, [BASE])

    def test_notification_posts_only_after_cover_verification(self):
        webhook = "https://example.test/fake"
        site = "https://zhuxinfei.github.io/ai-daily-site"
        for stem, kind, route in (
            (DATE, "日报", f"/2026/2026-11/{DATE}/"),
            ("2026-W49", "周报", "/blog/weekly/2026-w49/"),
        ):
            detail = site + route
            cover_url = f"{site}/images/cards/{stem}/header.png"
            main = rendered(f'<img src="{cover_url}"><a href="missing/">其他报告</a>')
            for ready in (False, True):
                with self.subTest(kind=kind, ready=ready), tempfile.TemporaryDirectory() as directory:
                    report = Path(directory) / f"{stem}.md"
                    report.write_text(MARKDOWN + f"\n![封面]({cover_url})\n", encoding="utf-8")
                    opener = Opener({detail: (main, "text/html")})
                    if ready:
                        opener.routes[cover_url] = ("image bytes", "image/png")

                    def send(req, timeout):
                        self.assertEqual(opener.requested, [detail, cover_url])
                        self.assertEqual(req.full_url, webhook)
                        return io.BytesIO(b'{"code":0}')

                    notifier = Path(__file__).with_name("feishu_notify.py")
                    with (
                        patch.dict(os.environ, {"FEISHU_WEBHOOK": webhook}),
                        patch.object(sys, "argv", [str(notifier), str(report)]),
                        patch("urllib.request.build_opener", return_value=opener),
                        patch("urllib.request.urlopen", side_effect=send) as post,
                        patch.object(site_ready, "time") as clock,
                    ):
                        clock.monotonic.return_value = 0
                        clock.sleep.side_effect = lambda _: clock.monotonic.configure_mock(return_value=float("inf"))
                        if ready:
                            runpy.run_path(str(notifier), run_name="__main__")
                            post.assert_called_once()
                            payload = json.loads(post.call_args.args[0].data)
                            self.assertIn(f"[查看完整{kind}]({detail})", json.dumps(payload, ensure_ascii=False))
                        else:
                            with self.assertRaisesRegex(SystemExit, "notification not sent"):
                                runpy.run_path(str(notifier), run_name="__main__")
                            post.assert_not_called()
                        self.assertEqual(opener.requested, [detail, cover_url])


if __name__ == "__main__":
    unittest.main()
