resource "aws_ssm_document" "example" {
  name          = "example"
  document_type = "Command"
  content       = <<EOF
{
  "schemaVersion": "2.2",
  "description": "List files",
  "mainSteps": [
    {
      "action": "aws:runShellScript",
      "name": "listFiles",
      "inputs": { "runCommand": ["ls -l"] }
    }
  ]
}
EOF

  permissions = {
    type        = "Share"
    account_ids = "111122223333, 444455556666"
  }
}
