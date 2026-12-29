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


def ats_window(db, start, end, feedback, *, unmatched=None):
    bounds = (start.isoformat(), end.isoformat())
    attempts, confirmed, unknown = db.execute("""
        SELECT count(*), count(*) FILTER (WHERE outcome='submitted_confirmed'),
               count(*) FILTER (WHERE outcome IN ('submission_unknown','unknown','in_progress','interrupted','timed_out'))
        FROM apply_attempts WHERE started_at >= ? AND started_at < ?
    """, bounds).fetchone()
    outcomes = {key: dict(yes=0, known=0) for key in
                ("parsing_error", "recruiter_response", "interview")}
    applications = linked = 0
    for owner, app, resume, letter in db.execute("""
        SELECT a.user_id, a.id,
               CASE WHEN a.cover_letter_content_version_id='' OR c.id IS NOT NULL THEN r.id END,
               CASE WHEN a.resume_content_version_id='' OR r.id IS NOT NULL THEN c.id END
        FROM jobs_applied a
        LEFT JOIN document_content_versions r
          ON r.id=a.resume_content_version_id AND r.user_id=a.user_id
        LEFT JOIN document_content_versions c
          ON c.id=a.cover_letter_content_version_id AND c.user_id=a.user_id
        WHERE a.applied_at >= ? AND a.applied_at < ?
    """, bounds):
        applications += 1
        if not (resume or letter):
            continue
        linked += 1
        scope = (owner, app, resume, letter)
        if unmatched is not None:
            unmatched.discard(scope)
        row = feedback.get(scope, {})
        for key, counts in outcomes.items():
            if row.get(key) is not None:
                counts["known"] += 1
                counts["yes"] += int(row[key])
    for counts in outcomes.values():
        counts["unknown"] = linked - counts["known"]

    costs = []
    for kind, sql in (
        ("ai", """SELECT task, pricing_status, success, cache_read_tokens>0,
                         count(*), sum(raw_cost_usd_micro), 0
                  FROM llm_usage_events WHERE created_at >= ? AND created_at < ?
                  GROUP BY 1,2,3,4"""),
        ("resource", """SELECT coalesce(nullif(work_category,''),resource_type),
                               pricing_status, success, NULL, count(*), sum(raw_cost_usd_micro),
                               sum(CASE WHEN unit='server_wall_ms' THEN duration_ms ELSE 0 END)
                        FROM resource_usage_events WHERE created_at >= ? AND created_at < ?
                        GROUP BY 1,2,3,4""")):
        for stage, status, ok, cached, n, raw, wall in db.execute(sql, bounds):
            costs.append(dict(kind=kind, stage=stage, pricing=status, success=bool(ok),
                              cache_read=None if cached is None else bool(cached),
                              events=n, raw_micro_usd=raw if status != "unpriced" else None,
                              server_wall_ms=wall))
    priced = sum(c["raw_micro_usd"] for c in costs if c["pricing"] == "priced")
    return dict(attempts=attempts, confirmed=confirmed, uncertain_attempts=unknown,
                applications=applications, version_linked=linked, feedback=outcomes,
                costs=costs, priced_micro_usd=priced,
                priced_micro_usd_per_confirmation=priced / confirmed if confirmed else None)


def reconcile(costs, forecasts):
    """Compare half-open window totals, never substitute zero for missing telemetry."""
    result = []
    seen = set()
    for row in forecasts:
        key = row["kind"], row["stage"]
        budget = row["micro_usd"]
        if (key in seen or key[0] not in ("ai", "resource")
                or not isinstance(key[1], str) or not key[1]
                or type(budget) is not int or budget < 0):
            raise ValueError("invalid or duplicate stage forecast")
        seen.add(key)
        events = [c for c in costs if (c["kind"], c["stage"]) == key]
        complete = bool(events) and all(c["pricing"] == "priced" for c in events)
        actual = sum(c["raw_micro_usd"] for c in events) if complete else None
        delta = actual - budget if complete else None
        result.append(dict(kind=key[0], stage=key[1], forecast_micro_usd=budget,
                           actual_micro_usd=actual, delta_micro_usd=delta,
                           alert="incomplete" if not complete else "over_budget" if delta > 0 else None))
    return result


def rollout_alerts(before, after):
    """Report investigation triggers only. Never authorize rollout from telemetry."""
    alerts = []
    old, new = before["ats"], after["ats"]
    estimates = new["forecast_comparison"]
    if not estimates:
        alerts.append("missing_forecast")
    planned = {(r["kind"], r["stage"]) for r in estimates}
    if any((c["kind"], c["stage"]) not in planned for c in new["costs"]):
        alerts.append("unplanned_stage")
    if any(c["pricing"] != "priced" for c in new["costs"]):
        alerts.append("incomplete_pricing")
    alerts.extend(sorted({r["alert"] for r in estimates if r["alert"]}))
    if new["uncertain_attempts"]:
        alerts.append("unresolved_attempts")
    if new["applications"] != new["version_linked"]:
        alerts.append("unlinked_applications")

    # Only compare the same measured stages with complete pricing in both
    # windows. A missing denominator or rate is not a zero-cost application.
    def priced_stages(window):
        if not window["costs"] or any(c["pricing"] != "priced" for c in window["costs"]):
            return set()
        return {(c["kind"], c["stage"]) for c in window["costs"]}

    stages = priced_stages(old)
    if not stages or stages != priced_stages(new) or not old["confirmed"] or not new["confirmed"]:
        alerts.append("unit_cost_unverified")
    elif new["priced_micro_usd"] * old["confirmed"] > old["priced_micro_usd"] * new["confirmed"]:
        alerts.append("unit_cost_increase")

    def compare_rate(metric, first, second, higher_is_worse):
        a, n = first
        b, m = second
        if min(n, m) < 30:
            alerts.append(metric + "_low_sample")
        if min(n, m) > 0 and (b * n > a * m if higher_is_worse else b * n < a * m):
            alerts.append(metric + "_regression")

    compare_rate("confirmation", (old["confirmed"], old["attempts"]),
                 (new["confirmed"], new["attempts"]), False)
    compare_rate("repeat", (before["same_review_after_answer"], before["requests"]),
                 (after["same_review_after_answer"], after["requests"]), True)
    for field in ("parsing_error", "recruiter_response", "interview"):
        first, second = old["feedback"][field], new["feedback"][field]
        if field == "parsing_error":
            compare_rate(field, (first["yes"], first["known"]),
                         (second["yes"], second["known"]), True)
        elif min(first["known"], second["known"]) < 30:
            alerts.append(field + "_low_sample")
    return alerts


def feedback_index(rows):
    index = {}
    for row in rows:
        key = tuple(row[k] for k in ("user_id", "application_id", "resume_id", "letter_id"))
        if (key in index or not all(key[:2]) or not any(key[2:])
                or any(v is not None and (not isinstance(v, str) or not v) for v in key)):
            raise ValueError("invalid or duplicate feedback scope")
        for field in ("parsing_error", "recruiter_response", "interview"):
            if row.get(field) is not None and type(row[field]) is not bool:
                raise ValueError("feedback requires boolean or null")
        index[key] = row
    return index


def compare(snapshot, rollout, days, *, ats=False, feedback=(), forecasts=()):
    if days < 1:
        raise ValueError("days must be positive")
    span = timedelta(days=days)
    with closing(sqlite3.connect(snapshot.resolve(strict=True).as_uri() + "?mode=ro",
                                 uri=True)) as db:
        db.execute("PRAGMA query_only = ON")
        db.execute("BEGIN")
        result = {"before": window(db, rollout - span, rollout),
                  "after": window(db, rollout, rollout + span)}
        if ats:
            index = feedback_index(feedback)
            unmatched = set(index)
            for part in result.values():
                part["ats"] = ats_window(db, date.fromisoformat(part["start"]),
                                         date.fromisoformat(part["end_exclusive"]), index,
                                         unmatched=unmatched)
            after = result["after"]["ats"]
            after["forecast_comparison"] = reconcile(after["costs"], forecasts)
            result["rollout_alerts"] = rollout_alerts(result["before"], result["after"])
            result["unmatched_feedback_count"] = len(unmatched)
            if unmatched:
                result["rollout_alerts"].append("unmatched_feedback")
        return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--snapshot", required=True, type=Path)
    parser.add_argument("--rollout", required=True, type=date.fromisoformat)
    parser.add_argument("--days", type=int, default=7)
    parser.add_argument("--ats", action="store_true")
    parser.add_argument("--feedback", type=Path)
    parser.add_argument("--forecast", type=Path)
    args = parser.parse_args()
    if (args.feedback or args.forecast) and not args.ats:
        parser.error("--feedback and --forecast require --ats")
    feedback = json.loads(args.feedback.read_text()) if args.feedback else []
    forecasts = json.loads(args.forecast.read_text()) if args.forecast else []
    print(json.dumps(compare(args.snapshot, args.rollout, args.days, ats=args.ats,
                             feedback=feedback, forecasts=forecasts), indent=2))
