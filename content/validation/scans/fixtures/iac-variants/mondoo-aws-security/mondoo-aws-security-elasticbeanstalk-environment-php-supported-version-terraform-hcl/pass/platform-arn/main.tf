resource "aws_elastic_beanstalk_application" "example" {
  name = "example"
}

resource "aws_elastic_beanstalk_environment" "example" {
  name                = "example"
  application         = aws_elastic_beanstalk_application.example.name
  platform_arn        = "arn:aws:elasticbeanstalk:us-east-1::platform/PHP 8.6 running on 64bit Amazon Linux 2023"
}
