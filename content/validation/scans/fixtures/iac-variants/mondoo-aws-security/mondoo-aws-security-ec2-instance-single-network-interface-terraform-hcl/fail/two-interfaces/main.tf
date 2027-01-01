resource "aws_instance" "example" {
  ami           = "ami-0123456789abcdef0"
  instance_type = "m6i.large"

  metadata_options {
    http_tokens = "required"
  }

  network_interface {
    device_index         = 0
    network_interface_id = "eni-0123456789abcde00"
  }

  network_interface {
    device_index         = 1
    network_interface_id = "eni-0123456789abcde10"
  }
}
