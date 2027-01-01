resource "aws_bedrockagent_prompt" "example" {
  name            = "example"
  default_variant = "default"

  customer_encryption_key_arn = "arn:aws:kms:us-east-1:123456789012:key/12345678-1234-1234-1234-123456789012"

  variant {
    name          = "default"
    model_id      = "amazon.nova-lite-v1:0"
    template_type = "TEXT"

    template_configuration {
      text {
        text = "Summarize this text: {{text}}"

        input_variable {
          name = "text"
        }
      }
    }
  }
}
