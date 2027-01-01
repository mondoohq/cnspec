resource "aws_organizations_policy" "ai_opt_out" {
  name    = "ai-services-opt-out"
  type    = "AISERVICES_OPT_OUT_POLICY"
  content = <<EOF
{
  "services": {
    "@@operators_allowed_for_child_policies": [
      "@@none"
    ],
    "default": {
      "opt_out_policy": {
        "@@assign": "optOut"
      }
    }
  }
}
EOF
}
