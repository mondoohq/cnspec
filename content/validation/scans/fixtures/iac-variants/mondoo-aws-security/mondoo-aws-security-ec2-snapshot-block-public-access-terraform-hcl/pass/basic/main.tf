# Compliant: all public sharing of EBS snapshots is blocked.
resource "aws_ebs_snapshot_block_public_access" "pass_example" {
  state = "block-all-sharing"
}
