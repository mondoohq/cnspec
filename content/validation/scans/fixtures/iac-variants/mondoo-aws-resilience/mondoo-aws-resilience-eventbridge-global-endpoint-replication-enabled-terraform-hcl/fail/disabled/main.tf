resource "aws_cloudwatch_event_endpoint" "example" {
  name     = "example"
  role_arn = "arn:aws:iam::123456789012:role/example-replication"

  event_bus {
    event_bus_arn = "arn:aws:events:us-east-1:123456789012:event-bus/example"
  }

  event_bus {
    event_bus_arn = "arn:aws:events:us-west-2:123456789012:event-bus/example"
  }

  replication_config {
    state = "DISABLED"
  }

  routing_config {
    failover_config {
      primary {
        health_check = "arn:aws:route53:::healthcheck/00000000-0000-0000-0000-000000000000"
      }

      secondary {
        route = "us-west-2"
      }
    }
  }
}
