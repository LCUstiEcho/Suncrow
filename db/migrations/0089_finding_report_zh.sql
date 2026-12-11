-- Chinese translation cache for the detailed vulnerability report.
-- report remains the canonical English Markdown written by the reporter;
-- report_zh is generated on demand from that exact body and cleared whenever
-- report is rewritten, so it can never outlive the text it translates.
ALTER TABLE findings ADD COLUMN IF NOT EXISTS report_zh TEXT NOT NULL DEFAULT '';
