If an assigned order has been stuck past the limit, propose unassign_courier using the observed status and courier_id. If it is picked_up, escalate to a person.
If the order is delivered or cancelled, the alert is stale: answer `wait`.
If the same kind was rejected for this order before, do not propose it again: escalate to a person.
