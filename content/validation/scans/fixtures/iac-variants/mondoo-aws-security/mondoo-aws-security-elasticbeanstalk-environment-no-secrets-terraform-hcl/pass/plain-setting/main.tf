# Compliant: the property is not a credential.
resource "aws_elastic_beanstalk_environment" "pass_example" {
  name                = "example"
  application         = "example"
  solution_stack_name = "64bit Amazon Linux 2023 v4.7.0 running Python 3.13"

  setting {
    namespace = "aws:elasticbeanstalk:application:environment"
    name      = "LOG_LEVEL"
    value     = "info"
  }
}
