import unittest

from pager import newest_first, page


class NewestFirstTest(unittest.TestCase):
    def test_order(self):
        rows = [{"id": 1}, {"id": 3}, {"id": 2}]
        self.assertEqual([r["id"] for r in newest_first(rows)], [3, 2, 1])


class PageTest(unittest.TestCase):
    def test_first_page(self):
        rows = [{"id": i} for i in range(1, 6)]
        shown, cursor = page(rows, 2)
        self.assertEqual([r["id"] for r in shown], [5, 4])
        self.assertIsNotNone(cursor)


if __name__ == "__main__":
    unittest.main()
