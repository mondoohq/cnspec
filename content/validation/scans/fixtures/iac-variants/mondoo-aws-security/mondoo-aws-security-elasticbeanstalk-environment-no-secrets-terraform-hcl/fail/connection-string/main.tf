# Non-compliant: a connection string with credentials in an environment property.
resource "aws_elastic_beanstalk_environment" "fail_example" {
  name                = "example"
  application         = "example"
  solution_stack_name = "64bit Amazon Linux 2023 v4.7.0 running Python 3.13"

  setting {
    namespace = "aws:elasticbeanstalk:application:environment"
    name      = "DATABASE_URL"
    value     = "postgres://app:example@db.example.com:5432/app"
  }
}
