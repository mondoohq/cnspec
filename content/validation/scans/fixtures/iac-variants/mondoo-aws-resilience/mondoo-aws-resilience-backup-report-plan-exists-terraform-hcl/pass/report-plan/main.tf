resource "aws_backup_vault" "daily" {
  name = "daily-backups"
}

resource "aws_backup_plan" "daily" {
  name = "daily-backups"

  rule {
    rule_name         = "daily"
    target_vault_name = aws_backup_vault.daily.name
    schedule          = "cron(0 3 * * ? *)"
  }
}

resource "aws_backup_report_plan" "jobs" {
  name        = "backup_jobs"
  description = "Daily list of all backup jobs"

  report_delivery_channel {
    formats        = ["CSV"]
    s3_bucket_name = "example-backup-reports"
  }

  report_setting {
    report_template = "BACKUP_JOB_REPORT"
  }
}
