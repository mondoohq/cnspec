data "aws_iam_policy_document" "example" {
  statement {
    effect    = "Allow"
    actions   = ["oam:CreateLink", "oam:UpdateLink"]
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

resource "aws_oam_sink" "example" {
  name = "example"
}

resource "aws_oam_sink_policy" "example" {
  sink_identifier = aws_oam_sink.example.arn
  policy          = data.aws_iam_policy_document.example.json
}
