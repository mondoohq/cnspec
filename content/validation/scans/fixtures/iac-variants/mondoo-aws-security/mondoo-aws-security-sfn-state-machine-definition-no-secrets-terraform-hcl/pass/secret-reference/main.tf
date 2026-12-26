# Compliant: the task receives the ARN of a secret.

resource "aws_sfn_state_machine" "pass_example" {
  name     = "example"
  role_arn = "arn:aws:iam::111122223333:role/sfn"

  definition = <<-EOT
    {
      "StartAt": "Load",
      "States": {
        "Load": {
          "Type": "Task",
          "Resource": "arn:aws:states:::lambda:invoke",
          "Parameters": {
            "FunctionName": "example-loader",
            "Payload": {
              "dbSecretArn": "arn:aws:secretsmanager:us-east-1:111122223333:secret:example/db-AbCdEf"
            }
          },
          "End": true
        }
      }
    }
  EOT
}
