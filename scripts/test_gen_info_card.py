import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import gen_info_card as card


class HeaderTitlesTest(unittest.TestCase):
    def test_complete_titles_fit_without_overlaps(self):
        main = "主标题完整保留，标点后面的文字也可以阅读。" * 6
        sidebar = "A long English headline includes every word of the original story. " * 4
        token = "UnbrokenIdentifier" * 70
        short = "普通短标题"
        stories = [token, short, short, short, short, short, sidebar, short, short, short, main]
        data = {
            "main_headline": main,
            "sub_headline": sidebar.strip() + "\n" + token,
            "top_stories": [{"title": title, "tag": "研究"} for title in stories],
        }
        font = card.resolve_font_path(None, "bold")
        draw_image = card.ImageDraw.Draw
        frames = []

        def record(image):
            texts = []
            frames.append(texts)
            draw = draw_image(image)
            draw_text = draw.text

            def text(xy, value, *, font, fill, **kwargs):
                texts.append((value, draw.textbbox(xy, value, font=font), font.size, fill))
                draw_text(xy, value, font=font, fill=fill, **kwargs)

            draw.text = text
            return draw

        with tempfile.TemporaryDirectory() as tmp, patch.object(card.ImageDraw, "Draw", record):
            output = Path(tmp) / "header.png"
            card.render_header_card(data, output, 1600, 1600, font, font)
            with card.Image.open(output) as image:
                width, height = image.size
                overflow = [(value, bounds) for value, bounds, _, fill in frames[0]
                            if fill == card.INK_MAIN and bounds[1] >= 1600]
                self.assertTrue(overflow, "fixture must draw titles below the original canvas")
                for value, bounds in overflow:
                    colors = image.crop(bounds).getcolors(256)
                    self.assertIn(card.INK_MAIN, {color for _, color in colors}, value)

        texts = frames[-1]
        expected = [main, sidebar, token, *stories]
        actual = [value for value, _, _, fill in texts if fill == card.INK_MAIN][2:-2]
        self.assertEqual("".join("".join(actual).split()), "".join("".join(expected).split()))
        self.assertTrue(all(size == 28 for value, _, size, _ in texts if value == short))
        self.assertGreater(height, 1600)
        for i, (value, (left, top, right, bottom), _, _) in enumerate(texts):
            self.assertTrue(0 <= left <= right <= width and 0 <= top <= bottom <= height, value)
            for other, (x1, y1, x2, y2), _, _ in texts[:i]:
                self.assertFalse(max(left, x1) < min(right, x2) and max(top, y1) < min(bottom, y2),
                                 (value, other))


if __name__ == "__main__":
    unittest.main()
