import unittest

from qa_release_replay import compare


class ReleaseComparisonTest(unittest.TestCase):
    def setUp(self):
        self.before = dict(questions=6, waits=2, resumes=1, timeouts=1,
                           candidate_prompts=6, abstentions=6, correct_abstentions=2,
                           repeat_prompts=4, correct_reuse=0,
                           wrong_reuse=0, other_holds=0, provider_calls=6,
                           reference_cost_micro_usd=3150, latency_p95_us=100000)
        self.after = dict(self.before, candidate_prompts=2, abstentions=2, repeat_prompts=0,
                          correct_reuse=4, provider_calls=2, reference_cost_micro_usd=1050,
                          latency_p95_us=100000)

    def test_expected_improvement(self):
        delta, passed = compare(self.before, self.after)
        self.assertTrue(passed)
        self.assertEqual(delta["repeat_prompts"], -4)
        self.assertEqual(delta["reference_cost_micro_usd"], -2100)

    def test_block_regressions(self):
        for changes in (dict(wrong_reuse=1, candidate_prompts=1, abstentions=1,
                             correct_abstentions=1),
                        dict(other_holds=1, candidate_prompts=1, abstentions=1,
                             correct_abstentions=1),
                        dict(repeat_prompts=1), dict(provider_calls=7),
                        dict(reference_cost_micro_usd=3151), dict(resumes=0, timeouts=2),
                        dict(latency_p95_us=2000001), dict(correct_abstentions=1)):
            with self.subTest(changes=changes):
                self.assertFalse(compare(self.before, dict(self.after, **changes))[1])

    def test_invalid_report(self):
        for changes in (dict(questions=5), dict(waits=1), dict(wrong_reuse=-1),
                        dict(resumes=True), dict(candidate_prompts=0)):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                compare(self.before, dict(self.after, **changes))
        del self.after["latency_p95_us"]
        with self.assertRaises(ValueError):
            compare(self.before, self.after)
        self.after["latency_p95_us"] = 100000
        del self.after["timeouts"]
        with self.assertRaises(ValueError):
            compare(self.before, self.after)
