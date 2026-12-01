import unittest

from pager import newest_first


class NewestFirstTest(unittest.TestCase):
    def test_order(self):
        rows = [{"id": 1}, {"id": 3}, {"id": 2}]
        self.assertEqual([r["id"] for r in newest_first(rows)], [3, 2, 1])


if __name__ == "__main__":
    unittest.main()
