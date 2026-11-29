If the order is picked_up, escalate to a person.
If the order is delivered or cancelled, the alert is stale: answer `wait`.
If the same kind was rejected for this order before, do not propose it again: escalate to a person.
If an assigned order has been stuck past the limit, find the cause before you act. Name the reads you need from the list you are given (the courier state, the store state), and name none when you have what you need.
- If the store's prep_state is preparing or not_started, the courier is not the cause: answer `wait`, and propose nothing.
- Otherwise propose unassign_courier using the observed status and courier_id. A courier state of offline confirms it.
