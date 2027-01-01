resource "aws_bedrockagent_data_source" "documents" {
  name              = "documents"
  knowledge_base_id = "KB12345678"

  data_source_configuration {
    type = "S3"
    s3_configuration {
      bucket_arn = "arn:aws:s3:::example-documents"
    }
  }
}
