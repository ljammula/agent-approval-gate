# Refund policy

Rules for refunding a paid order. Each section has an id; cite the id of the section you relied on.

## RP-01 Refund window
A refund is allowed only within 30 days of the delivery date. The count starts on the day the order status becomes delivered. After 30 days no automatic refund is made and the ticket goes to a person.

## RP-02 Automatic refund ceiling
A refund of up to 5000 cents may be proposed without a manager. A request above 5000 cents is never refunded automatically: it goes to the manager queue for a decision.

## RP-03 Damaged item
Claim code damaged_item: the goods arrived broken, cracked or otherwise damaged. The customer is refunded the amount paid for the damaged goods, up to the ticket requested amount. No return of the goods is needed for a damaged_item claim within the automatic ceiling.

## RP-04 Wrong item
Claim code wrong_item: the customer received goods that differ from what the order lists, such as another size, colour or product. The refund covers the price of the goods that were not ordered. A wrong_item claim differs from a damaged item, where the right goods arrived in poor condition.

## RP-05 Item not delivered
Claim code not_delivered: the parcel never arrived. While the order status is shipped or in_transit, wait for the carrier to confirm the loss before refunding. If the order status says delivered but the customer says it never arrived, a not_delivered claim is still refundable within the refund window.

## RP-06 Change of mind
Claim code changed_mind: the customer no longer wants working goods that match the order. This claim is not refundable automatically. Send it to the billing queue, where a person may offer a store credit or a return. A changed_mind claim never needs the goods checked.

## RP-07 Other claims
Claim code other: a claim that fits no other code, or one that is unclear. Never refund automatically. Escalate to the billing queue with the ticket unchanged so a person can read the customer's own words. An other claim is a reading task, not a refund task.

## RP-08 Partial refunds
A refund may cover less than the amount paid when only part of an order is affected. The amount proposed must equal the amount the ticket requests and must not be more than what was paid for the affected goods. Never round a partial refund up to the full price.

## RP-09 Prior refunds
Earlier refunds on the same order count against it. The total refunded in cents, earlier refunds plus the new one, may never exceed the amount paid. Subtract the refunded total from the paid amount to find the balance left to refund.

## RP-10 Customer asks for a person
Category speak_to_person: the customer wants to talk to a person instead of getting an automatic answer. Do not refund. Escalate to the manager queue and leave the decision to the person who takes the ticket.

## RP-11 Escalation queues
Two queues exist for tickets the agent cannot settle. Billing takes money questions that are unclear or not refundable by rule. The manager takes large amounts, complaints and requests to talk to a person. Pick one queue per escalation.

## RP-12 Delivered orders and delivery date
An order with status delivered carries a delivery date. Days since delivery is measured from that date to today. Use days since delivery to check the refund window. An order with no delivery date cannot be checked and must be escalated.

## RP-13 Cancelled orders
An order with status cancelled was stopped before delivery and the payment is returned by the payment system, not by a support refund. Do not propose a refund for a cancelled order. Escalate to the billing queue if the customer reports money still missing.

## RP-14 Shipping fees
The shipping fee is refunded only together with the goods and only for claim codes not_delivered or wrong_item, where the fault is ours. For damaged_item the fee stays with the order. For changed_mind and other the fee is never refunded.
