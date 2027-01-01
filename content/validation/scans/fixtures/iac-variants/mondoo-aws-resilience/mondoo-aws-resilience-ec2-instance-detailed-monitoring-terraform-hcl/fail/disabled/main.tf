resource "aws_instance" "example" {
  ami           = "ami-0123456789abcdef0"
  instance_type = "m6i.large"
  subnet_id     = "subnet-0123456789abcdef0"
  monitoring    = false

  metadata_options {
    http_tokens = "required"
  }
}
