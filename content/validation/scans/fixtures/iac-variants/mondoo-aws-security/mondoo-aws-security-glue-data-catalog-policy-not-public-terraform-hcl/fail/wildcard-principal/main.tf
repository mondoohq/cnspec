# Non-compliant: every AWS account may read the catalog.
resource "aws_glue_resource_policy" "fail_example" {

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { AWS = "*" }
      Action    = ["glue:GetTables"]
      Resource  = "*"
    }]
  })
}
