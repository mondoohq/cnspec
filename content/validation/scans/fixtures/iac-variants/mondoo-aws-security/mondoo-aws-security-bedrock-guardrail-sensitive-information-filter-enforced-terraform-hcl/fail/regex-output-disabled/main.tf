resource "aws_bedrock_guardrail" "assistant" {
  name                      = "assistant"
  blocked_input_messaging   = "Your request cannot be processed."
  blocked_outputs_messaging = "The response was blocked."

  sensitive_information_policy_config {
    regexes_config {
      name    = "ticket-id"
      pattern = "TCK-[0-9]{6}"
      action  = "ANONYMIZE"
      output_enabled = false
    }
  }
}
