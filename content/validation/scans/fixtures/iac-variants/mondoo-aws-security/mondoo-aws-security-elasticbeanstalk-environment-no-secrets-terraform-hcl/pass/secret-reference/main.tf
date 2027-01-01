# Compliant: the password is referenced from Secrets Manager.
resource "aws_elastic_beanstalk_environment" "pass_example" {
  name                = "example"
  application         = "example"
  solution_stack_name = "64bit Amazon Linux 2023 v4.7.0 running Python 3.13"

  setting {
    namespace = "aws:elasticbeanstalk:application:environmentsecrets"
    name      = "DB_PASSWORD"
    value     = "arn:aws:secretsmanager:us-east-1:111122223333:secret:example-db-AbCdEf"
  }
}
