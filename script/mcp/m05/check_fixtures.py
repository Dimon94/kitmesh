from pathlib import Path
import re
import unittest

from fixtures import Observation, fixtures, observe

HERE = Path(__file__).parent


class Fixtures(unittest.TestCase):
    def readback(self):
        return {f.name: observe(f) for f in fixtures()}

    def test_readback_distinguishes_cases(self):
        self.assertEqual(self.readback(), {
            "empty-tools": Observation(True, 1, (), 0, 0, True, ()),
            "two-pages": Observation(True, 2, ("search", "fetch"), 0, 0, True, ()),
            "missing-page": Observation(False, 1, ("search",), 0, 0, True, ()),
            "wrong-round": Observation(True, 1, ("fresh",), 0, 3, True, ()),
            "wrong-connection": Observation(False, 0, (), 0, 3, False, ()),
            "blocked-release": Observation(True, 1, ("search",), 0, 0, False, ("directory",)),
            "call-violation": Observation(True, 1, ("search",), 2, 0, True, ()),
        })

    def test_index_lists_twelve_scenarios_and_known_fixtures(self):
        index = (HERE / "SCENARIOS.md").read_text(encoding="utf-8")
        self.assertEqual(re.findall(r"^\| (M05-S\d+) \|", index, re.M), [f"M05-S{i}" for i in range(1, 13)])
        for f in fixtures():
            self.assertIn(f.scenario, index)
            self.assertIn(f"`{f.name}`", index)


if __name__ == "__main__":
    unittest.main()
