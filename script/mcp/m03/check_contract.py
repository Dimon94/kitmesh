from dataclasses import asdict, replace
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from contract import Event, Failure, Stage, judge, samples, start


class ContractCheck(unittest.TestCase):
    def test_samples_and_start_signature(self):
        cases = samples()
        self.assertEqual(
            [(case.scenario, case.protocol, case.http_response) for case in cases],
            [("S2", "http", "json"), ("S2", "http", "event-stream"), ("S3", "sse", None), ("S7", "stdio", None)],
        )
        self.assertEqual(len({case.challenge for case in cases}), len(cases))
        self.assertEqual(len({case.round_id for case in cases}), len(cases))
        self.assertEqual(cases[-1].server["args"], ["blue sky", ""])
        for case in cases:
            with self.subTest(protocol=case.protocol), TemporaryDirectory() as work:
                self.assertEqual(case.server["type"], case.protocol)
                self.assertIn("${TEST_MCP_VALUE}", json.dumps(case.server))
                with self.assertRaises(NotImplementedError):
                    start(case, work=Path(work))

    def test_receipt_requires_list_call_and_current_round(self):
        for case in samples():
            with self.subTest(protocol=case.protocol, response=case.http_response):
                connection = "synthetic-connection"
                call_id = "synthetic-call"
                run, connected, protocol, listed, called, result = (
                    Event(stage, case.protocol, case.round_id, connection) for stage in Stage
                )
                listed = replace(listed, tools=(case.tool,))
                called = replace(called, tool=case.tool, call_id=call_id, challenge=case.challenge)
                result = replace(result, call_id=call_id, challenge=case.challenge)
                prefix = (run, connected, protocol)
                complete = (*prefix, listed, called, result)
                for label, events, stage, failure in (
                    ("只读回配置", (), Stage.RUN, Failure.INCOMPLETE),
                    ("认证被拒绝", (run, replace(connected, failure=Failure.AUTH_REJECTED)), Stage.CONNECTION, Failure.AUTH_REJECTED),
                    ("只完成握手", prefix, Stage.LIST, Failure.INCOMPLETE),
                    ("未列举", (*prefix, called, result), Stage.LIST, Failure.INCOMPLETE),
                    ("重复列举目标", (*prefix, replace(listed, tools=(case.tool, case.tool)), called, result), Stage.LIST, Failure.MISMATCH),
                    ("未调用", (*prefix, listed), Stage.CALL, Failure.INCOMPLETE),
                    ("无回执", complete[:-1], Stage.RESULT, Failure.INCOMPLETE),
                    ("错挑战", (*complete[:-1], replace(result, challenge="wrong")), Stage.RESULT, Failure.MISMATCH),
                    ("旧回执", (*complete[:-1], replace(result, round_id="previous")), Stage.RESULT, Failure.MISMATCH),
                    ("错连接", (*complete[:-1], replace(result, connection="previous")), Stage.RESULT, Failure.MISMATCH),
                    ("错调用", (*complete[:-1], replace(result, call_id="previous")), Stage.RESULT, Failure.MISMATCH),
                    ("工具失败", (*complete[:-1], replace(result, failure=Failure.TOOL)), Stage.RESULT, Failure.TOOL),
                ):
                    with self.subTest(label=label):
                        verdict = judge(case, connection, events)
                        self.assertFalse(verdict.matched)
                        self.assertEqual((verdict.stage, verdict.failure), (stage, failure))
                verdict = judge(case, connection, complete)
                self.assertTrue(verdict.matched)
                self.assertEqual(asdict(verdict), dict(
                    protocol=case.protocol, stage=Stage.RESULT, matched=True, count=6, failure=None,
                ))


if __name__ == "__main__":
    unittest.main(verbosity=2)
