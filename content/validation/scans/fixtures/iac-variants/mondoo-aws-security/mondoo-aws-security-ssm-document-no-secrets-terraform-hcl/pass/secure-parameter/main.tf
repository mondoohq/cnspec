# Compliant: the script reads the password from a SecureString parameter at run time.

resource "aws_ssm_document" "pass_example" {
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
            - realm join example.internal --user svc-join --one-time-password "$(aws ssm get-parameter --name example-join-password --with-decryption --query Parameter.Value --output text)"
  EOT
}
