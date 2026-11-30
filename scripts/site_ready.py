"""Readiness checks for the public report and its direct on-site resources."""
import re
import time
import urllib.request
from html.parser import HTMLParser
from urllib.parse import urljoin, urlsplit, urldefrag


class ReportNotReady(Exception):
    pass


def origin(url):
    parsed = urlsplit(url)
    return parsed.scheme, parsed.netloc


def normalized(text):
    return re.sub(r"[\s*_`]+", "", text)


class ReportHTML(HTMLParser):
    def __init__(self):
        super().__init__()
        self.main = False
        self.title = []
        self.headings = []
        self.body = []
        self.current = None
        self.resources = set()
        self.invisible = False

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if tag == "main":
            self.main = True
        if not self.main:
            return
        if tag in {"script", "style"}:
            self.invisible = True
        if self.invisible:
            return
        if tag in {"h1", "h2", "h3", "h4", "h5", "h6"}:
            self.current = (tag, [])
        ref = attrs.get({"a": "href", "img": "src"}.get(tag))
        if ref and not ref.startswith("#"):
            self.resources.add((ref, tag == "img"))

    def handle_endtag(self, tag):
        if tag == "main":
            self.main = False
        if tag in {"script", "style"}:
            self.invisible = False
        if self.current and tag == self.current[0]:
            text = normalized("".join(self.current[1]))
            (self.title if tag == "h1" else self.headings).append(text)
            self.current = None

    def handle_data(self, data):
        if self.main and not self.invisible:
            if self.current:
                self.current[1].append(data)
            else:
                self.body.append(data)


class SameSiteRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if origin(newurl) != origin(req.full_url):
            raise ReportNotReady("an on-site resource redirected outside the site")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def open_resource(opener, url, image, timeout):
    req = urllib.request.Request(url, headers={"Cache-Control": "no-cache"})
    with opener.open(req, timeout=timeout) as response:
        if response.status != 200 or urlsplit(response.geturl()).path.rstrip("/").lower() != urlsplit(url).path.rstrip("/").lower():
            raise ReportNotReady("unexpected response or redirect for " + urlsplit(url).path)
        content_type = response.headers.get_content_type()
        if image:
            if not content_type.startswith("image/") or not response.read(1):
                raise ReportNotReady("image is not available: " + urlsplit(url).path)
            return None
        if content_type != "text/html":
            raise ReportNotReady("expected a rendered page: " + urlsplit(url).path)
        doc = ReportHTML()
        doc.feed(response.read(2 << 20).decode("utf-8", errors="replace"))
        if not any(doc.title) or not normalized("".join(doc.body)):
            raise ReportNotReady("page has no readable report: " + urlsplit(url).path)
        if any(re.search(r"尚未发布|等待生成|还没准备好|准备中|未找到|notfound|404", title, re.I) for title in doc.title):
            raise ReportNotReady("placeholder page: " + urlsplit(url).path)
        return doc


def markdown_headings(content):
    in_fence = False
    for line in content.splitlines():
        if line.lstrip().startswith("```"):
            in_fence = not in_fence
        if not in_fence and (match := re.match(r"^#{2,6}\s+(.+)$", line)):
            yield normalized(match[1])


def check_report(opener, url, title, content, deadline):
    def fetch(resource, image=False):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise ReportNotReady("site verification timed out")
        return open_resource(opener, resource, image, min(8, remaining))

    doc = fetch(url)
    if normalized(title) not in doc.title:
        raise ReportNotReady("the expected report title is not visible")
    if not all(any(expected in actual for actual in doc.headings) for expected in markdown_headings(content)):
        raise ReportNotReady("not all report sections are visible yet")

    checked = {(url, False)}
    for ref, image in sorted(doc.resources):
        resource = urldefrag(urljoin(url, ref))[0]
        key = (resource, image)
        if origin(resource) == origin(url) and key not in checked:
            fetch(resource, image)
            checked.add(key)


def wait_for_report(url, title, content, timeout=180):
    opener = urllib.request.build_opener(SameSiteRedirect())
    deadline = time.monotonic() + timeout
    while True:
        try:
            check_report(opener, url, title, content, deadline)
            return
        except (OSError, ReportNotReady) as err:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise ReportNotReady(str(err)) from err
            time.sleep(min(10, remaining))
