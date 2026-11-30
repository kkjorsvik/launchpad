# ECS service execution identity

Creates one execution role, its inline policy, and one CloudWatch log group for a
service. It creates no cluster, task definition, service, load balancer or network.
Use it when adding a service to an existing ECS cluster.

ECS uses the role to pull images from one repository and write logs to one group.
The application does not receive an AWS task role from this module. The policy
contains no image-push, IAM-management, secret-read or application permissions.
Registry authentication is the only statement with an unrestricted resource.
Logs expire after seven days by default.

The trust policy limits assumption to ECS tasks in the configured account and
region. It does not restrict assumption to a particular cluster or task family;
controls on who can pass the role remain necessary. A later deployment-role change
must explicitly grant permission to pass this role before CI can deploy the service.

Inputs and security defaults mirror the existing `ecs-platform` execution resources.
That module is kept intact to preserve the original foundation's state addresses.
A future consolidation must explicitly review resource moves; introducing this
module alone does not migrate or broaden existing permissions.

The caller supplies an exact repository ARN, role name prefix, account, region,
log group and tags. Keep accounts and role ARNs out of public examples and logs.
Mock tests verify the trust policy, exact image/log permission scope, retention
and invalid inputs. They do not prove live IAM effectiveness or provision resources.
