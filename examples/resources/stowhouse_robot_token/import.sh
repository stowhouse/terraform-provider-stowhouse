# A robot token is imported by its name (its id). The token itself is not
# imported: the server shows it only when it is created, so `token` stays
# unset in state.
terraform import stowhouse_robot_token.plan terraform-plan
