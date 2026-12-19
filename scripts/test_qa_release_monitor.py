from contextlib import closing
from datetime import date
from pathlib import Path
import sqlite3
import tempfile
import unittest

from qa_release_monitor import compare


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

    def test_missing_snapshot_is_not_created(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root, "missing.db")
            with self.assertRaises(FileNotFoundError):
                compare(path, date.today(), 1)
            self.assertFalse(path.exists())
