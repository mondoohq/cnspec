resource "aws_bedrockagent_prompt" "example" {
  name            = "example"
  default_variant = "default"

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
