data "aws_iam_policy_document" "example" {
  statement {
    effect    = "Allow"
    actions   = ["schemas:DescribeRegistry", "schemas:DescribeSchema", "schemas:ListSchemas"]
    resources = ["*"]

    principals {
      type        = "AWS"
      identifiers = ["*"]
    }

    condition {
      test     = "StringEquals"
      variable = "aws:PrincipalOrgID"
      values   = ["o-exampleorgid"]
    }
  }
}

resource "aws_schemas_registry" "example" {
  name = "example"
}

resource "aws_schemas_registry_policy" "example" {
  registry_name = aws_schemas_registry.example.name
  policy        = data.aws_iam_policy_document.example.json
}
