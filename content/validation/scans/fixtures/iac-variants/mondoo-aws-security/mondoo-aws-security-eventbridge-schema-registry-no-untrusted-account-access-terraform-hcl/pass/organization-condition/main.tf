resource "aws_schemas_registry" "example" {
  name = "example"
}

resource "aws_schemas_registry_policy" "example" {
  registry_name = aws_schemas_registry.example.name
  policy        = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid = "OrganizationReadAccess"
      Effect = "Allow"
      Principal = "*"
      Action = ["schemas:DescribeRegistry", "schemas:DescribeSchema", "schemas:ListSchemas"]
      Resource = "*"
      Condition = {
        StringEquals = {
          "aws:PrincipalOrgID" = "o-exampleorgid"
        }
      }
    }]
  })
}
