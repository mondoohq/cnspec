resource "aws_elastic_beanstalk_application" "example" {
  name = "example"
}

resource "aws_elastic_beanstalk_environment" "example" {
  name                = "example"
  application         = aws_elastic_beanstalk_application.example.name
  solution_stack_name = "64bit Amazon Linux 2 v3.9.4 running PHP 8.1"
}
