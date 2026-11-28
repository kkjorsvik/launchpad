# Network module

A dedicated VPC with two public subnets in different availability zones, an
internet gateway, and one public route table. It does not create a NAT gateway,
VPC endpoints, or Elastic IPs, so it adds no hourly charges.

- Subnets do not hand out public addresses by default
  (`map_public_ip_on_launch = false`); a service must request one explicitly.
- The VPC's default security group is declared with no rules, which removes
  the default allow-all rules. That behavior is checked against real AWS after an
  apply, because the mocked tests cannot see provider-computed rule lists.
- Each subnet takes a /24 from the VPC range (default `10.42.0.0/16`).
- Public subnets plus public task addresses are a deliberate cost choice for a
  small dev workload: they avoid roughly $33 per month for a NAT gateway. Tasks are
  protected by security groups, not by network position.

Inputs: `name`, `cidr_block`, `availability_zones` (default `us-east-1a`,
`us-east-1b`), `tags`. Outputs: `vpc_id`, `vpc_cidr_block`, `public_subnet_ids`.

```sh
terraform -chdir=infra/modules/network init -backend=false -input=false -lockfile=readonly
terraform -chdir=infra/modules/network validate
terraform -chdir=infra/modules/network test
```
