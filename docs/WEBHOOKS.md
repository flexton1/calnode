# Booking webhooks

Open **Webhooks → New webhook**, enter the destination's HTTPS URL, and choose
the **Calendly** payload format. Select all event types or choose the specific
types that should trigger the webhook. You can receive bookings you are assigned
to host. Workspace admins can also receive bookings on event types they own.
The JSON preview shows the request body with sample data before you save.

Once a matching booking is confirmed, Calnode sends a JSON `POST` with
`event` set to `invitee.created`. The primary host and workspace admins receive
intake answers on their eligible subscriptions. For cohosts, the event type's
**List intake answers in the host's booking email** setting also controls
answer delivery. When no answers are available, `questions_and_answers` is an
empty array.

`cancel_url`, `reschedule_url`, and provider-specific fields such as
`text_reminder_number` are `null`. Use the authenticated Calnode booking API for
cancellation. The payload's user and invitee URIs are identifiers.
[Calendly's example payload](https://developer.calendly.com/api-docs/calendly-api/webhooks/get-sample-webhook-data)

## Replace the Calendly trigger in n8n

1. Add a **Webhook** trigger with **HTTP Method** set to **POST** and **Respond**
   set to **Immediately** so workflow waits can run after delivery is acknowledged.
   [n8n Webhook documentation](https://docs.n8n.io/integrations/builtin/core-nodes/n8n-nodes-base.webhook/)
2. Replace the old **Calendly Trigger** with an **Edit Fields** node named
   `Calendly Trigger`. Connect the Webhook to it and connect it to the nodes
   that previously received the trigger output. In **JSON** mode, set the
   **JSON Output** expression to `{{ JSON.stringify($json.body) }}` and leave
   **Include Other Input Fields** off. This preserves existing expressions
   such as `$('Calendly Trigger').item.json.payload.email`.
   [n8n Edit Fields documentation](https://docs.n8n.io/integrations/builtin/core-nodes/n8n-nodes-base.set/)
3. Update the acceptance workflow's **Filter** if the event type name changes.
   Change **HTTP Request** to `POST /v1/bookings/{id}/cancel` on your Calnode
   instance. Authenticate with an `X-API-Key` for the primary booking host or a
   Calnode admin. The final segment of `payload.scheduled_event.uri` is the
   booking ID.
4. In **Commission only?**, keep the commission-only flag condition and replace
   the cancellation response check with
   `{{ $json.status === 'cancelled' && !$json.error }}`. Keep **Include Response
   Headers and Status** off in **HTTP Request** so the booking status is at the
   top level. Replace **Get rebook link** and the email's
   `resource.scheduling_url` reference with the Calnode booking page for the
   event type, `https://<your-calnode-host>/book/<event-type-slug>`.
   [n8n HTTP Request documentation](https://docs.n8n.io/integrations/builtin/core-nodes/n8n-nodes-base.httprequest/#response)
5. In **Append row in sheet**, **Create a database page**, and **Create or update
   a contact**, look up intake answers by the question label you configured in
   Calnode. Optional questions can be skipped, which shifts later answers in
   the array. This expression returns an empty string when an answer is absent.

   ```javascript
   {{ ($('Calendly Trigger').item.json.payload.questions_and_answers ?? [])
     .find(({ question }) => question === 'Company size')?.answer ?? '' }}
   ```

6. Publish the n8n workflow and save its **Production URL** as the destination
   in Calnode. Create a booking for a matching event type and check **Executions**
   in n8n or the webhook's delivery log in Calnode.
