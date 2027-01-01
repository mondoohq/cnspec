resource "aws_schemas_registry" "example" {
  name = "example"
}

resource "aws_schemas_registry_policy" "example" {
  registry_name = aws_schemas_registry.example.name
  policy        = <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "PublicAccess",
      "Effect": "Allow",
      "Principal": "*",
      "Action": [
        "schemas:DescribeRegistry",
        "schemas:DescribeSchema",
        "schemas:ListSchemas"
      ],
      "Resource": "*"
    }
  ]
}
EOF
}
