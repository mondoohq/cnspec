resource "aws_schemas_registry" "example" {
  name = "example"
}

resource "aws_schemas_registry_policy" "example" {
  registry_name = aws_schemas_registry.example.name
  policy        = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid = "PartnerAccess"
      Effect = "Allow"
      Principal = {
        AWS = ["arn:aws:iam::111122223333:root", "444455556666"]
      }
      Action = ["schemas:DescribeRegistry", "schemas:DescribeSchema", "schemas:ListSchemas"]
      Resource = "*"
    }]
  })
}
