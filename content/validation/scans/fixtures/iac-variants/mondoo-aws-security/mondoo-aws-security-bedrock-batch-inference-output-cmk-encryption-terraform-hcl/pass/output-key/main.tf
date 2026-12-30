resource "aws_bedrock_model_invocation_job" "tickets" {
  job_name = "tickets"
  model_id = "amazon.nova-lite-v1:0"
  role_arn = "arn:aws:iam::123456789012:role/batch"

  input_data_config {
    s3_input_data_config {
      s3_uri = "s3://example-batch-input/records.jsonl"
    }
  }

  output_data_config {
    s3_output_data_config {
      s3_uri               = "s3://example-batch-output/"
      s3_encryption_key_id = "arn:aws:kms:us-east-1:123456789012:key/11111111-2222-3333-4444-555555555555"
    }
  }
}
