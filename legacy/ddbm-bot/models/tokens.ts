export interface Token {
  id: string;
  name: string;
  plural: string;
  limits: TokenLimit;
}

export interface TokenLimit {
  daily?: number;
  weekly?: number;
}

export interface Transaction {
  id: string;
  user_id: string;
  sender_user_id: string;
  token: string;
  amount: number;
  source: string;
  createdAt: number;
}

export interface TokenUserTotal {
  token: string;
  user_id: string;
  total: string;
}
