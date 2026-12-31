resource "aws_mskconnect_connector" "example" {
  name                       = "example"
  kafkaconnect_version       = "3.7.x"
  service_execution_role_arn = "arn:aws:iam::123456789012:role/example-connector"

  connector_configuration = {
    "connector.class" = "io.confluent.connect.s3.S3SinkConnector"
    "tasks.max"       = "1"
    "topics"          = "example"
  }

  capacity {
    provisioned_capacity {
      mcu_count    = 1
      worker_count = 1
    }
  }

  kafka_cluster {
    apache_kafka_cluster {
      bootstrap_servers = "b-1.example.kafka.eu-central-1.amazonaws.com:9098"

      vpc {
        security_groups = ["sg-0123456789abcdef0"]
        subnets         = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]
      }
    }
  }

  kafka_cluster_client_authentication {
    authentication_type = "IAM"
  }

  kafka_cluster_encryption_in_transit {
    # encryption_type defaults to PLAINTEXT
  }

  plugin {
    custom_plugin {
      arn      = "arn:aws:kafkaconnect:eu-central-1:123456789012:custom-plugin/example/abcdef01-2345-6789-abcd-ef0123456789-1"
      revision = 1
    }
  }
}
