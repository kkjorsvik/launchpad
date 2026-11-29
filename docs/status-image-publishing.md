# Status API image publishing

The **Publish Status Image** workflow builds and smoke-tests the status API through
the shared `build-service` action. It resolves the reviewed image destination before
assuming the dedicated status publisher role, tags the tested image with the full
commit SHA, pushes it, and checks that ECR reports the expected digest.

This workflow is manual (`workflow_dispatch`), requires `main`, and runs only when
the repository variable `PUBLISH_STATUS_API` is exactly `true`. An unset variable
keeps it off. There is no deployment job. The status binding stays `enabled = false`.
Neither merging this workflow nor creating the role enables publishing automatically.

## Activation after separate review

1. Review a live Terraform plan for the status repository, lifecycle policy,
   publisher role and policy, including any drift in existing resources.
2. Obtain approval and apply that plan. Verify scanning coverage without replacing
   account-wide scanning settings for personal repositories.
3. Configure `AWS_STATUS_PUBLISH_ROLE_ARN` as a GitHub Actions secret using the
   `status_image_publisher_role_arn` output privately. Keep the existing API secret.
4. With approval to publish, set `PUBLISH_STATUS_API=true` and manually run
   **Publish Status Image** from `main`.
5. Check the workflow summary's repository, commit and digest. This verifies image
   publication only; it does not verify a running ECS service.

No AWS resources, secrets or repository variables were changed while preparing this
workflow. These steps remain outstanding. To disable future publishing, unset the
variable or set it to `false`; that does not stop an already running job.

## Boundaries and reruns

`service-publish-config` validates the manifest, service, environment, owner, port,
health paths and reviewed binding, but exports only region and repository. It can
resolve image storage while runtime deployment is disabled. It does not establish
that storage exists or authorize publishing. The workflow gate, reviewed caller,
role trust and scoped IAM policy supply separate controls.

`service-deployment-config` still refuses disabled bindings. The new publishing
command cannot export cluster/service targets or turn deployment on.

The role is scoped to the status repository, but both publishers trust the same
repository/main identity. Workflow review and branch protection remain necessary;
this is not an isolation boundary between teams or main-branch workflows.

The publishing script receives an already tested local image. On reruns it retains
an existing commit tag, validates its digest, and confirms the registry result
without overwriting the immutable tag. It still builds/tests the checked-out commit
before checking for an existing publication. Digest verification on this path
confirms the existing tag, not equivalence with the newly rebuilt local image.

Failures stop the job before reporting success. The script masks the account ID,
keeps the full registry URL out of the summary, and logs Docker out after a push
attempt. Original API publishing remains on its current workflow; the new script
is the tested publishing helper for this additional route.

Local mock tests cover reruns and failed lookup, login, push and digest confirmation.
Live role assumption, registry access and publishing remain untested until activation.
