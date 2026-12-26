# Compliant: a parameter named password is declared, no value is hardcoded.

resource "aws_ssm_document" "pass_example" {
  name            = "example-join-domain"
  document_type   = "Command"
  document_format = "YAML"

  content = <<-EOT
    schemaVersion: "2.2"
    description: Join the instance to the directory.
    parameters:
      password:
        type: String
        description: Password of the join account.
    mainSteps:
      - action: aws:runShellScript
        name: join
        inputs:
          runCommand:
            - echo joined
  EOT
}
