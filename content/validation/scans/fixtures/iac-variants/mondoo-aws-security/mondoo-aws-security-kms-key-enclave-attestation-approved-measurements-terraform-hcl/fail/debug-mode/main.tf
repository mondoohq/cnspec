resource "aws_kms_key" "example" {
  description = "Key for the enclave"
  policy      = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid = "KeyAdministration"
      Effect = "Allow"
      Principal = {
        AWS = "arn:aws:iam::111122223333:root"
      }
      Action = ["kms:Create*", "kms:Describe*", "kms:Enable*", "kms:List*", "kms:Put*", "kms:Update*", "kms:Disable*", "kms:Get*", "kms:Delete*", "kms:ScheduleKeyDeletion", "kms:CancelKeyDeletion"]
      Resource = "*"
    }, {
      Sid = "EnclaveDecrypt"
      Effect = "Allow"
      Principal = {
        AWS = "arn:aws:iam::111122223333:root"
      }
      Action = "kms:Decrypt"
      Resource = "*"
      Condition = {
        StringEqualsIgnoreCase = {
          "kms:RecipientAttestation:PCR0" = "000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000"
        }
      }
    }]
  })
}
