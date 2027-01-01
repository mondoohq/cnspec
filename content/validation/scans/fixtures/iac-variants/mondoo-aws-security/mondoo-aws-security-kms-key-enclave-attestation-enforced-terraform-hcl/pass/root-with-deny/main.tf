resource "aws_kms_key" "enclave" {
  description         = "Data key for the signing enclave"
  enable_key_rotation = true

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid       = "EnableIamPolicies"
        Effect    = "Allow"
        Principal = { AWS = "arn:aws:iam::111122223333:root" }
        Action    = "kms:*"
        Resource  = "*"
      },
      {
        Sid       = "DenyWithoutAttestation"
        Effect    = "Deny"
        Principal = { AWS = "*" }
        Action    = ["kms:Decrypt", "kms:GenerateDataKey*", "kms:DeriveSharedSecret", "kms:GenerateRandom"]
        Resource  = "*"
        Condition = { Null = { "kms:RecipientAttestation:ImageSha384" = "true" } }
      },
    ]
  })
}
