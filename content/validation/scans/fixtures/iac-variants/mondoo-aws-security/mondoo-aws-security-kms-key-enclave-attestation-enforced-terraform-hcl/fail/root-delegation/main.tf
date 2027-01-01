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
        Sid       = "EnclaveDecrypt"
        Effect    = "Allow"
        Principal = { AWS = "arn:aws:iam::111122223333:role/enclave-parent-instance" }
        Action    = "kms:Decrypt"
        Resource  = "*"
        Condition = { StringEqualsIgnoreCase = { "kms:RecipientAttestation:ImageSha384" = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0" } }
      },
    ]
  })
}
