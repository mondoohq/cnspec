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
            - export API_TOKEN=$(aws ssm get-parameter --name "$API_TOKEN_PARAMETER" --with-decryption --query Parameter.Value --output text)
            - npm run build
      artifacts:
        baseDirectory: dist
        files:
          - "**/*"
  EOT
}

resource "aws_amplify_branch" "example" {
  app_id      = aws_amplify_app.example.id
  branch_name = "production"

  environment_variables = {
    API_TOKEN_PARAMETER = "/example/api-token"
  }
}
