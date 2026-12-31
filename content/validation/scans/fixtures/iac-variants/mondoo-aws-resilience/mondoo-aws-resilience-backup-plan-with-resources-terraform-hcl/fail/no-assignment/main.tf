resource "aws_backup_vault" "daily" {
  name = "daily-backups"
}

resource "aws_backup_plan" "daily" {
  name = "daily-backups"

  rule {
    rule_name         = "daily"
    target_vault_name = aws_backup_vault.daily.name
    schedule          = "cron(0 3 * * ? *)"

    lifecycle {
      delete_after = 35
    }
  }
}
