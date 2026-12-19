"""Compare aggregate Q&A metrics in adjacent UTC windows on a SQLite snapshot."""
import argparse
from contextlib import closing
from datetime import date, timedelta
import json
from pathlib import Path
import sqlite3


def window(db, start, end):
    bounds = (start.isoformat(), end.isoformat())

    def query(sql):
        return db.execute(sql, bounds).fetchone()

    free, answered = query("""
        SELECT count(*) FILTER (WHERE outcome <> 'model'), count(*)
        FROM answer_outcomes
        WHERE outcome IN ('profile','fact','mapping','document','model')
          AND updated_at >= ? AND updated_at < ?
    """)
    requests, repeats = query("""
        SELECT count(*), count(*) FILTER (WHERE r.review_id <> '' AND EXISTS (
            SELECT 1 FROM application_input_requests p
            WHERE p.user_id = r.user_id AND p.review_id = r.review_id
              AND p.state = 'answered' AND p.id <> r.id
              AND julianday(p.closed_at) <= julianday(r.created_at)))
        FROM application_input_requests r
        WHERE r.created_at >= ? AND r.created_at < ?
    """)
    links, deferred = query("""
        SELECT count(*), count(*) FILTER (WHERE state = 'deferred')
        FROM application_input_jobs WHERE created_at >= ? AND created_at < ?
    """)
    calls, cost, background, background_cost = query("""
        SELECT count(*) FILTER (WHERE apply_attempt_id <> ''),
               coalesce(sum(raw_cost_usd_micro) FILTER (WHERE apply_attempt_id <> ''), 0),
               count(*) FILTER (WHERE task = 'background_answer'),
               coalesce(sum(raw_cost_usd_micro) FILTER (WHERE task = 'background_answer'), 0)
        FROM llm_usage_events WHERE created_at >= ? AND created_at < ?
    """)
    rejections, = query("""
        SELECT count(*) FROM question_meaning_rejections
        WHERE rejected_at >= ? AND rejected_at < ?
    """)
    return dict(start=bounds[0], end_exclusive=bounds[1], answered=answered,
                free_share=free / answered if answered else None,
                requests=requests, same_review_after_answer=repeats,
                application_links=links, currently_deferred_links=deferred,
                attempt_calls=calls, attempt_cost_micro_usd=cost,
                background_calls=background, background_cost_micro_usd=background_cost,
                meaning_rejections=rejections)


def compare(snapshot, rollout, days):
    if days < 1:
        raise ValueError("days must be positive")
    span = timedelta(days=days)
    with closing(sqlite3.connect(snapshot.resolve(strict=True).as_uri() + "?mode=ro",
                                 uri=True)) as db:
        db.execute("PRAGMA query_only = ON")
        db.execute("BEGIN")
        return {"before": window(db, rollout - span, rollout),
                "after": window(db, rollout, rollout + span)}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--snapshot", required=True, type=Path)
    parser.add_argument("--rollout", required=True, type=date.fromisoformat)
    parser.add_argument("--days", type=int, default=7)
    args = parser.parse_args()
    print(json.dumps(compare(args.snapshot, args.rollout, args.days), indent=2))
