resource "aws_fsx_ontap_file_system" "volumes" {
  deployment_type     = "MULTI_AZ_1"
  storage_capacity    = 1024
  throughput_capacity = 128
  subnet_ids          = [aws_subnet.a.id, aws_subnet.b.id]
  preferred_subnet_id = aws_subnet.a.id
}
