resource "aws_bedrock_guardrail" "example" {
  name                      = "example"
  blocked_input_messaging   = "Your request cannot be processed."
  blocked_outputs_messaging = "The response was blocked."

  content_policy_config {
    filters_config {
      type            = "PROMPT_ATTACK"
      input_strength  = "HIGH"
      output_strength = "NONE"
    }

    filters_config {
      type            = "HATE"
      input_strength  = "HIGH"
      output_strength = "HIGH"
    }
  }
}
