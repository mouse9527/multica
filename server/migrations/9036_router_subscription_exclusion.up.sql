-- Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription (M-802).
--
-- Two new tables; router_subscription and the other Router tables stay as
-- they are.
--
-- router_subscription_exclusion: an issue, with all of its descendants, that
-- one subscription no longer covers. Capture, reconcile, dispatch and the
-- coverage reads treat the subscription's scope as its project or tree minus
-- these trees; another subscription, of the same agent or another, is not
-- affected. Deleting the row takes the tree back into the scope. Only the
-- subscription's own changes write it: the subscription is changed under the
-- same rules (the audit record is an 'update' in router_subscription_change,
-- whose action list stays as it is).
--
-- router_exclusion_request: one Super Agent (from_subscription_id) asking
-- another agent's Super Agent (subscription_id) to drop a tree both receive.
-- It changes nothing by itself. Dispatch delivers it to the asked chat in a
-- batch of its own when no events carry it (delivered_task_id); that Super
-- Agent excludes the tree from its own subscription, which deletes the
-- request, or declines it (declined_at), and the decline is delivered back
-- to the asking chat the same way (answer_task_id). A failed batch hands
-- both back, like its events.
--
-- No foreign keys (repo rule); the primary keys are the only indexes, so
-- there is no concurrent index file. As in 9014, the DDL runs through EXECUTE
-- inside a DO block so sqlc does not see the table.

DO $router$
BEGIN
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_subscription_exclusion (
        subscription_id UUID NOT NULL,
        issue_id        UUID NOT NULL,
        workspace_id    UUID NOT NULL,
        reason          TEXT NOT NULL DEFAULT '',
        created_by_type TEXT NOT NULL,
        created_by_id   UUID,
        created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
        PRIMARY KEY (subscription_id, issue_id)
    )
    $ddl$;
    EXECUTE $ddl$
    CREATE TABLE IF NOT EXISTS router_exclusion_request (
        subscription_id      UUID NOT NULL,
        issue_id             UUID NOT NULL,
        workspace_id         UUID NOT NULL,
        from_subscription_id UUID NOT NULL,
        reason               TEXT NOT NULL DEFAULT '',
        created_by_type      TEXT NOT NULL,
        created_by_id        UUID,
        created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
        delivered_task_id    UUID,
        declined_at          TIMESTAMPTZ,
        answer_task_id       UUID,
        PRIMARY KEY (subscription_id, issue_id, from_subscription_id)
    )
    $ddl$;
END
$router$;
