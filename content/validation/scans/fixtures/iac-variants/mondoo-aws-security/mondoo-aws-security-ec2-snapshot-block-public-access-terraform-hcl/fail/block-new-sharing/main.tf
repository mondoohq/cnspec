# Non-compliant: snapshots that are already public stay public.
resource "aws_ebs_snapshot_block_public_access" "fail_example" {
  state = "block-new-sharing"
}
