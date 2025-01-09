import {
  ChatInputCommandInteraction,
  Colors,
  EmbedBuilder,
  EmbedField,
  SlashCommandSubcommandBuilder,
} from "discord.js";
import { TOKENS } from "./tokens.ts";
import { TokenUserTotal } from "../../models/tokens.ts";
import { sleepAndDeleteReply } from "../helper/helper.ts";
import { DbTransactions } from "../../db/transactions.ts";

export default {
  subCommand: (subcommand: SlashCommandSubcommandBuilder) =>
    subcommand.setName("leaderboard").setDescription(
      "See the leaders of each token",
    ).addStringOption((option) =>
      option.setName("token").setDescription(
        "The token type you're giving.",
      ).setRequired(false).addChoices(
        TOKENS.map((t) => ({ name: t.name, value: t.id })),
      )
    ),

  execute: async (interaction: ChatInputCommandInteraction) => {
    const target_token = interaction.options.getString("token", false);

    const message = new EmbedBuilder();
    message.setColor(Colors.Gold);

    if (!target_token) {
      message.setTitle("Token Leaderboard");

      for (const t of TOKENS) {
        const getTokenTotals = DbTransactions.GetTokenTotals(t.id);
        if (getTokenTotals.ok && getTokenTotals.value.length > 0) {
          const tokenTotals = getTokenTotals.value;
          const fields = createEmbeddedLeaderboard(tokenTotals, 3);

          message.addFields({ name: "\u200B", value: t.name });
          message.addFields(fields);
        }
      }
    } else {
        const token = TOKENS.find((t) => t.id === target_token)!;
        const title = token.name.replace(" token", "");
        message.setTitle(`${title} Leaderboard`);
    
        const getTokenTotals = DbTransactions.GetTokenTotals(token.id);
        if (getTokenTotals.ok && getTokenTotals.value.length > 0) {
            const tokenTotals = getTokenTotals.value;
            const fields = createEmbeddedLeaderboard(tokenTotals, 10);

            message.addFields(fields);
        }
    }

    await interaction.reply({embeds: [message], ephemeral: true});
  },
};

function createEmbeddedLeaderboard(
  tokenTotals: TokenUserTotal[],
  limit: number
): EmbedField[] {
  let postions = "";
  let names = "";
  let totals = "";

  for (const [i, t] of tokenTotals.slice(0, limit).entries()) {
    postions += `${i + 1}\n`;
    names += `<@${t.user_id}>\n`;
    totals += `${t.total}\n`;
  }

  return [
    { name: "#", value: postions, inline: true },
    { name: "Name", value: names, inline: true },
    { name: "Tokens", value: totals, inline: true },
  ];
}
