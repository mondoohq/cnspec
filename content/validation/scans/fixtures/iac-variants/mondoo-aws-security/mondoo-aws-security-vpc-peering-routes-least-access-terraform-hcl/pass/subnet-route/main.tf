resource "aws_vpc_peering_connection" "shared" {
  vpc_id      = aws_vpc.app.id
  peer_vpc_id = aws_vpc.shared.id
  auto_accept = true
}

resource "aws_route_table" "app" {
  vpc_id = aws_vpc.app.id
}

resource "aws_route" "to_shared" {
  route_table_id            = aws_route_table.app.id
  destination_cidr_block    = "10.20.4.0/24"
  vpc_peering_connection_id = aws_vpc_peering_connection.shared.id
}
