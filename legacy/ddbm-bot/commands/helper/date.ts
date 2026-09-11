export const convertToUtc = (date: Date): number => {
  return Date.UTC(
    date.getUTCFullYear(),
    date.getUTCMonth(),
    date.getUTCDate(),
    date.getUTCHours(),
    date.getUTCMinutes(),
    date.getUTCSeconds(),
  );
};

export const getUtcNow = (): number => {
  return convertToUtc(new Date());
};

export const getBeginningOfToday = (): Date => {
  const today = new Date();

  if (today.getHours() <= 3) {
    today.setDate(today.getDate() - 1);
  }

  today.setHours(3, 0, 0, 0);

  return today;
};

export const getBeginningOfWeek = (): Date => {
  const monday = new Date();
  monday.setDate(monday.getDate() - (monday.getDay() + 6) % 7);

  // Set time to 3AM TODAY if its past midnight in PST. Set to YESTERDAY's 3AM if its before midnight PST.
  if (monday.getHours() <= 3) {
    monday.setDate(monday.getDate() - 1);
  }

  monday.setHours(3, 0, 0, 0);

  return monday;
};
