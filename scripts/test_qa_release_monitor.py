from contextlib import closing
from datetime import date
from pathlib import Path
import sqlite3
import tempfile
import unittest

from qa_release_monitor import compare, reconcile, rollout_alerts


class MonitorTest(unittest.TestCase):
    def test_windows_and_scoped_counts(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root, "snapshot #1.db")
            with closing(sqlite3.connect(path)) as db:
                db.executescript("""
                    CREATE TABLE answer_outcomes(outcome, updated_at);
                    INSERT INTO answer_outcomes VALUES ('fact','2026-01-02'),
                        ('model','2026-01-02'), ('pending','2026-01-02'), ('fact','2026-01-03');
                    CREATE TABLE application_input_requests(id,user_id,review_id,state,created_at,closed_at);
                    INSERT INTO application_input_requests VALUES
                        (1,'private','r','answered','2026-01-01','2026-01-01 23:00'),
                        (2,'private','r','waiting','2026-01-02',NULL),
                        (3,'other','r','waiting','2026-01-02',NULL);
                    CREATE TABLE application_input_jobs(state,created_at);
                    INSERT INTO application_input_jobs VALUES ('deferred','2026-01-02');
                    CREATE TABLE llm_usage_events(apply_attempt_id,task,raw_cost_usd_micro,created_at);
                    INSERT INTO llm_usage_events VALUES ('id','apply',20,'2026-01-02 12:00:00 +0000 UTC'),
                        ('','background_answer',5,'2026-01-02'), ('','other',10,'2026-01-02');
                    CREATE TABLE question_meaning_rejections(rejected_at);
                    INSERT INTO question_meaning_rejections VALUES ('2026-01-02');
                """)
            original = path.read_bytes()
            report = compare(path, date(2026, 1, 2), 1)
            self.assertEqual(path.read_bytes(), original)
            self.assertNotIn("private", str(report))
            self.assertIsNone(report["before"]["free_share"])
            self.assertEqual(report["after"], dict(
                start="2026-01-02", end_exclusive="2026-01-03", answered=2,
                free_share=0.5, requests=2, same_review_after_answer=1,
                application_links=1, currently_deferred_links=1, attempt_calls=1,
                attempt_cost_micro_usd=20, background_calls=1,
                background_cost_micro_usd=5, meaning_rejections=1))

            with closing(sqlite3.connect(path)) as db:
                db.executescript("""
                    CREATE TABLE apply_attempts(outcome,started_at);
                    INSERT INTO apply_attempts VALUES ('submitted_confirmed','2026-01-02'),
                        ('submission_unknown','2026-01-02'),('submitted_confirmed','2026-01-03');
                    CREATE TABLE jobs_applied(user_id,id,resume_content_version_id,
                                              cover_letter_content_version_id,applied_at);
                    INSERT INTO jobs_applied VALUES ('private','a','secret','','2026-01-02'),
                        ('other','b','secret','letter','2026-01-02'),
                        ('other','c','','letter','2026-01-02');
                    CREATE TABLE document_content_versions(id,user_id);
                    INSERT INTO document_content_versions VALUES ('secret','private'),('letter','other');
                    ALTER TABLE llm_usage_events ADD COLUMN pricing_status DEFAULT 'priced';
                    ALTER TABLE llm_usage_events ADD COLUMN success DEFAULT 1;
                    ALTER TABLE llm_usage_events ADD COLUMN cache_read_tokens DEFAULT 4;
                    CREATE TABLE resource_usage_events(work_category,resource_type,pricing_status,
                        success,raw_cost_usd_micro,unit,duration_ms,created_at);
                    INSERT INTO resource_usage_events VALUES ('verify','cpu','unpriced',0,0,
                        'server_wall_ms',125,'2026-01-02');
                """)
            original = path.read_bytes()
            row = dict(user_id="private", application_id="a", resume_id="secret",
                       letter_id=None, parsing_error=False, interview=True)
            def read(rows):
                return compare(path, date(2026, 1, 2), 1, ats=True, feedback=rows)
            result = read([row, dict(row, user_id="other", application_id="c")])
            self.assertEqual(result["unmatched_feedback_count"], 1)
            self.assertIn("unmatched_feedback", result["rollout_alerts"])
            matched = read([row])
            self.assertEqual(matched["unmatched_feedback_count"], 0)
            self.assertNotIn("unmatched_feedback", matched["rollout_alerts"])
            self.assertIsNone(result["before"]["ats"]["priced_micro_usd_per_confirmation"])
            after = result["after"]["ats"]
            self.assertEqual((after["attempts"], after["confirmed"], after["uncertain_attempts"]), (2, 1, 1))
            self.assertEqual((after["applications"], after["version_linked"]), (3, 2))
            self.assertEqual(after["feedback"]["interview"], dict(yes=1, known=1, unknown=1))
            self.assertEqual(after["feedback"]["parsing_error"], dict(yes=0, known=1, unknown=1))
            self.assertEqual(after["feedback"]["recruiter_response"]["unknown"], 2)
            self.assertEqual(after["priced_micro_usd_per_confirmation"], 35)
            self.assertTrue(after["costs"][0]["cache_read"])
            self.assertFalse(after["costs"][-1]["success"])
            self.assertEqual(after["costs"][-1]["server_wall_ms"], 125)
            self.assertIsNone(after["costs"][-1]["raw_micro_usd"])
            for value in ("private", "secret", "letter"):
                self.assertNotIn(value, str(result))
            for rows in ([row, row], [dict(row, interview="yes")]):
                with self.assertRaises(ValueError):
                    read(rows)
            self.assertEqual(path.read_bytes(), original)
            self.assertEqual(report, compare(path, date(2026, 1, 2), 1))

    def test_rollout_alerts_use_rates_and_never_treat_unknown_as_no(self):
        def window(n):
            return dict(requests=n, same_review_after_answer=n // 10, ats=dict(
                priced_micro_usd=n * 5, confirmed=n // 2, attempts=n, uncertain_attempts=0, applications=n,
                version_linked=n, feedback={name: dict(known=n, yes=n // 10) for name in
                    ("interview", "recruiter_response", "parsing_error")},
                costs=[dict(kind="ai", stage="score", pricing="priced")],
                forecast_comparison=[dict(kind="ai", stage="score", alert=None)]))
        before, after = window(30), window(60)
        self.assertEqual(rollout_alerts(before, after), [])
        after["ats"]["priced_micro_usd"] += 1
        self.assertEqual(rollout_alerts(before, after), ["unit_cost_increase"])
        for key, value in (("confirmed", 0), ("costs", []),
                           ("costs", [dict(kind="ai", stage="new", pricing="priced")]),
                           ("costs", [dict(kind="ai", stage="score", pricing="unpriced")])):
            baseline = window(30)
            baseline["ats"][key] = value
            alerts = rollout_alerts(baseline, after)
            self.assertIn("unit_cost_unverified", alerts)
            self.assertNotIn("unit_cost_increase", alerts)
        after["same_review_after_answer"] += 1
        new = after["ats"]
        new["confirmed"] -= 1
        new["feedback"]["parsing_error"]["yes"] += 1
        new["feedback"]["interview"]["known"] = 0
        new["costs"].append(dict(kind="resource", stage="render", pricing="unpriced"))
        new["forecast_comparison"][0]["alert"] = "over_budget"
        new["uncertain_attempts"] = 1
        new["version_linked"] -= 1
        self.assertCountEqual(rollout_alerts(before, after), [
            "unit_cost_unverified", "unplanned_stage", "incomplete_pricing", "over_budget", "unresolved_attempts",
            "unlinked_applications", "repeat_regression", "confirmation_regression",
            "parsing_error_regression", "interview_low_sample"])
        empty = window(0)
        empty["ats"]["forecast_comparison"] = []
        warnings = rollout_alerts(empty, empty)
        self.assertIn("missing_forecast", warnings)
        self.assertIn("confirmation_low_sample", warnings)
        self.assertFalse(any("regression" in a for a in warnings))

    def test_forecast(self):
        event = dict(kind="ai", stage="apply", pricing="priced", raw_micro_usd=6)
        plan = [dict(kind="ai", stage="apply", micro_usd=10)]
        self.assertEqual(reconcile([event, event], plan)[0]["delta_micro_usd"], 2)
        self.assertEqual(reconcile([event, event], plan)[0]["alert"], "over_budget")
        self.assertIsNone(reconcile([event], plan)[0]["alert"])
        for events in ([], [event, dict(event, pricing="estimated")]):
            self.assertIsNone(reconcile(events, plan)[0]["actual_micro_usd"])
            self.assertEqual(reconcile(events, plan)[0]["alert"], "incomplete")
        with self.assertRaises(ValueError):
            reconcile([event], plan + plan)

    def test_missing_snapshot_is_not_created(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root, "missing.db")
            with self.assertRaises(FileNotFoundError):
                compare(path, date.today(), 1)
            self.assertFalse(path.exists())
