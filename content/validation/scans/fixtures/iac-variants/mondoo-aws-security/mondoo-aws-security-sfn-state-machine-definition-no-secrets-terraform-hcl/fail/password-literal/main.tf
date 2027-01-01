# Non-compliant: the task input holds a literal password.

resource "aws_sfn_state_machine" "fail_example" {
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
              "password": "correct-horse-battery"
            }
          },
          "End": true
        }
      }
    }
  EOT
}
