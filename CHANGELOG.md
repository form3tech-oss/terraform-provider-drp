## Unreleased

FEATURES:

* resource/drp_machine_set_pool: add `machine_id` to look up the machine by UUID

DEPRECATIONS:

* resource/drp_machine_set_pool: `name` is deprecated in favour of `machine_id`
* resource/drp_machine_set_pool: `address` is deprecated and will be removed in a future major release

BUG FIXES:

* resource/drp_machine_set_pool: changing `pool` now updates the machine
* resource/drp_machine_set_pool: pool drift is detected on refresh
* resource/drp_machine_set_pool: a machine deleted outside Terraform is removed from state on refresh and on destroy

## 2.2.0

FEATURES:

* convert provider framework from SDKv2
