export interface Token {
  id: string;
  name: string;
  plural: string;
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
