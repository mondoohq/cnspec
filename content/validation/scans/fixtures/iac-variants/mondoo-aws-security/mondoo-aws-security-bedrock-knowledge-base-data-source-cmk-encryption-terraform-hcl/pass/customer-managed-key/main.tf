resource "aws_bedrockagent_data_source" "documents" {
  name              = "documents"
  knowledge_base_id = "KB12345678"

  data_source_configuration {
    type = "S3"
    s3_configuration {
      bucket_arn = "arn:aws:s3:::example-documents"
    }
  }

  server_side_encryption_configuration {
    kms_key_arn = "arn:aws:kms:us-east-1:123456789012:key/11111111-2222-3333-4444-555555555555"
  }
}
