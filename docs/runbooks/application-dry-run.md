# Test native applications without submitting

Start the server with `go run ./cmd/server -addr 127.0.0.1:8081 -dry-run` after building the web app. Use a dedicated QA instance. Stop any normal workers using the same account first. The flag applies to all users on this server until shutdown. It does not change saved review settings or control other servers.

Refresh the dashboard and verify **Dry run · Submissions disabled**. Use **Run without submitting** for AI Apply or **Start dry run** for Automation Bot. Keep both review switches enabled for later normal use. If the banner is absent, stop.

- Native LinkedIn and SEEK forms use the preparation scanner, even when adaptive mode is configured. External applications and unverified navigation stop. Scores, candidate questions, time limits, document checks and usage limits still apply.
- Sites may store drafts and attachments. Browser time, generated documents, model calls, application attempts and answer history are real. Use only authorized accounts and documents. Never invent an answer during live QA.
- A completed scan reports `dry_run` for AI Apply and `dry_run_complete` in attempt history. A hold or cancellation is incomplete. Check the application count and approved queue after testing.
- Approval and queue processing are disabled. Existing queued work can run after a normal restart. Stop automation and check the queue before restarting without the flag. Refresh open tabs after switching servers.
