resource "aws_amplify_app" "example" {
  name                 = "example"
  iam_service_role_arn = "arn:aws:iam::123456789012:role/example-amplify"

  environment_variables = {
    API_TOKEN_PARAMETER = "/example/api-token"
  }

  build_spec = <<-EOT
    version: 1
    frontend:
      phases:
        build:
          commands:
            - export AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE
            - npm run build
      artifacts:
        baseDirectory: dist
        files:
          - "**/*"
  EOT
}
