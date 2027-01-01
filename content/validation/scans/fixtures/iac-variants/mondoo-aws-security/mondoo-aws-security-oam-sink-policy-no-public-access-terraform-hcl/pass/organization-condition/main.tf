resource "aws_oam_sink" "example" {
  name = "example"
}

resource "aws_oam_sink_policy" "example" {
  sink_identifier = aws_oam_sink.example.arn
  policy          = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid = "OrganizationLinks"
      Effect = "Allow"
      Principal = "*"
      Action = ["oam:CreateLink", "oam:UpdateLink"]
      Resource = "*"
      Condition = {
        StringEquals = {
          "aws:PrincipalOrgID" = "o-exampleorgid"
        }
      }
    }]
  })
}
