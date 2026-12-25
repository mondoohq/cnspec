# Non-compliant: the script writes a private key.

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
            - echo "-----BEGIN OPENSSH PRIVATE KEY-----" > /root/.ssh/id_ed25519
  EOT
}
