import { KV, KvKeyArea } from "../../db.ts";
import { RateLimit, TokenLimit, Transaction } from "../../models/tokens.ts";
import { LOG } from "../../logger.ts";
import { TOKENS } from "../tokens/tokens.ts";
import {
  convertToUtc,
  getBeginningOfToday,
  getBeginningOfWeek,
} from "./date.ts";

export const checkTokenRateLimit = async (
  id: string,
  userId: string,
  limits: TokenLimit,
): Promise<[boolean, number, number, string]> => {
  const iter = await KV.list<Transaction>({
    prefix: ["transactions"],
  });

  const transactionsAll: Transaction[] = [];
  for await (const { value } of iter) {
    transactionsAll.push(value);
  }

  const transactions = transactionsAll.filter((t) =>
    t.token === id && t.sender_user_id === userId
  );

  const yesterday = convertToUtc(getBeginningOfToday());
  const lastWeek = convertToUtc(getBeginningOfWeek());

  if (limits.daily) {
    const dailyTotal = transactions.filter((t) => t.createdAt > yesterday)
      .reduce((total, t) => total + t.amount, 0);

    if (dailyTotal >= limits.daily) {
      return [false, dailyTotal, limits.daily, "today"];
    }
  }

  if (limits.weekly) {
    const weeklyTotal = transactions.filter((t) => t.createdAt > lastWeek)
      .reduce((total, t) => total + t.amount, 0);

    if (weeklyTotal >= limits.weekly) {
      return [false, weeklyTotal, limits.weekly, "this week"];
    }
  }

  return [true, transactions.length, 0, ""];
};
