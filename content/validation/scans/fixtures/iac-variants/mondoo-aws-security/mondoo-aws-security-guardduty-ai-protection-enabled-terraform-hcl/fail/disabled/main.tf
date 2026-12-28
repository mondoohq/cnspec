resource "aws_guardduty_detector" "example" {
  enable = true
}

resource "aws_guardduty_detector_feature" "ai_protection" {
  detector_id = aws_guardduty_detector.example.id
  name        = "AI_PROTECTION"
  status      = "DISABLED"
}
