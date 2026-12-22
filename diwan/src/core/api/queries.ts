import type { DescMessage, DescMethodUnary, MessageInitShape } from "@bufbuild/protobuf"
import { createQueryOptions } from "@connectrpc/connect-query"
import { getWorkspace } from "@fidraq/proto/fidraq/dashboard/workspace/v1/workspace-WorkspaceService_connectquery"
import { transport } from "./api-client"

export function queryOf<I extends DescMessage, O extends DescMessage>(schema: DescMethodUnary<I, O>, input: MessageInitShape<I>) {
  return createQueryOptions(schema, input, { transport })
}

export const workspaceQuery = () => queryOf(getWorkspace, {})
