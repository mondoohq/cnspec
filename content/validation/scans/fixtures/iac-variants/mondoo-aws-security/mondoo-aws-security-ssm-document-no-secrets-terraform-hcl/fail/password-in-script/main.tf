# Non-compliant: the script assigns a literal password.

resource "aws_ssm_document" "fail_example" {
  name            = "example-join-domain"
  document_type   = "Command"
  document_format = "YAML"

  content = <<-EOT
    schemaVersion: "2.2"
    description: Join the instance to the directory.
    mainSteps:
      - action: aws:runShellScript
        name: join
        inputs:
          runCommand:
            - JOIN_PASSWORD=correct-horse-battery
            - realm join example.internal --user svc-join
  EOT
}
