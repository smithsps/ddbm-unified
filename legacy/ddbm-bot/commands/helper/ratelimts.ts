import { DbTransactions } from "../../db/transactions.ts";
import { TokenLimit } from "../../models/tokens.ts";
import {
  convertToUtc,
  getBeginningOfToday,
  getBeginningOfWeek,
} from "./date.ts";

export const checkTokenRateLimit = async (
  token: string,
  userId: string,
  limits: TokenLimit,
): Promise<[boolean, number, number, string]> => {
  const yesterday = convertToUtc(getBeginningOfToday());
  const lastWeek = convertToUtc(getBeginningOfWeek());

  const getTransactions = DbTransactions.GetTransactionsSentByUserTokenDate(
    userId,
    token,
    lastWeek,
  );

  if (!getTransactions.ok) {
    return [false, -1, -1, "error"];
  }

  const transactions = getTransactions.value;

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
