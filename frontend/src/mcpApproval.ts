import type { MCPCommandRequest, MCPVaultUnlockRequest } from "./types";

type ApprovalTiming = Pick<
  MCPCommandRequest & MCPVaultUnlockRequest,
  "createdAt" | "expiresAt"
>;

export function approvalDeadline(request: ApprovalTiming): number | undefined {
  return request.expiresAt ??
    (request.createdAt ? request.createdAt + 120_000 : undefined);
}

export function isApprovalExpired(request: ApprovalTiming, now = Date.now()): boolean {
  const deadline = approvalDeadline(request);
  return deadline !== undefined && now >= deadline;
}

export function isApprovalGone(error: string): boolean {
  return /(命令请求|解锁请求).*(不存在|已处理|超时|过期|取消)/.test(error);
}
