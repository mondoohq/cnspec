resource "aws_bedrock_guardrail" "assistant" {
  name                      = "assistant"
  blocked_input_messaging   = "Your request cannot be processed."
  blocked_outputs_messaging = "The response was blocked."

  sensitive_information_policy_config {
    pii_entities_config {
      type   = "EMAIL"
      action = "ANONYMIZE"
    }
    pii_entities_config {
      type   = "CREDIT_DEBIT_CARD_NUMBER"
      action = "BLOCK"
      output_action = "NONE"
    }
  }
}
