# Non-compliant: tasks get a public IP.
resource "aws_ecs_task_set" "fail_example" {
  cluster         = "example"
  service         = "example"
  task_definition = "arn:aws:ecs:us-east-1:111122223333:task-definition/example:1"
  launch_type     = "FARGATE"

  network_configuration {
    subnets          = ["subnet-0123456789abcdef0"]
    security_groups  = ["sg-0123456789abcdef0"]
    assign_public_ip = true
  }
}
