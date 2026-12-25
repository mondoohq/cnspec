# Non-compliant: the task input holds an AWS access key ID.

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
              "uploadUser": "AKIAIOSFODNN7EXAMPLE"
            }
          },
          "End": true
        }
      }
    }
  EOT
}
