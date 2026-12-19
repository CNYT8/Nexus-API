/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React from 'react';
import * as LobeIcons from '@lobehub/icons';

const lobeIconAliases = {
  MiMo: 'XiaomiMiMo',
  'MiMo.Color': 'XiaomiMiMo',
};

const MODEL_GROUP_ICON_RULES = [
  {
    keywords: ['openrouter'],
    icon: 'OpenRouter',
  },
  {
    keywords: ['siliconflow', 'siliconcloud', '硅基'],
    icon: 'SiliconCloud.Color',
  },
  {
    keywords: ['claude', 'anthropic'],
    icon: 'Claude.Color',
  },
  {
    keywords: ['azure'],
    icon: 'AzureAI.Color',
  },
  {
    keywords: ['gpt', 'openai', 'chatgpt', 'dall-e', 'whisper', 'sora'],
    patterns: [/(?:^|[^a-z0-9])o[134](?:[^a-z0-9]|$)/],
    icon: 'OpenAI',
  },
  {
    keywords: ['gemini', 'gemma', 'vertex'],
    icon: 'Gemini.Color',
  },
  {
    keywords: ['deepseek', '深度求索'],
    icon: 'DeepSeek.Color',
  },
  {
    keywords: [
      'glm',
      'chatglm',
      'zhipu',
      'cogview',
      'cogvideo',
      '智谱',
      '清言',
    ],
    icon: 'Zhipu.Color',
  },
  {
    keywords: ['minimax', 'abab', 'hailuo', '海螺'],
    icon: 'Minimax.Color',
  },
  {
    keywords: ['qwen', 'qwq', 'tongyi', 'wanx', '通义', '千问', '百炼'],
    icon: 'Qwen.Color',
  },
  {
    keywords: ['kimi', 'moonshot', '月之暗面'],
    icon: 'Moonshot',
  },
  {
    keywords: ['doubao', 'volcengine', 'ark', 'seedream', '豆包', '火山'],
    icon: 'Doubao.Color',
  },
  {
    keywords: ['grok', 'xai'],
    icon: 'Grok',
  },
  {
    keywords: [
      'mistral',
      'mixtral',
      'codestral',
      'pixtral',
      'ministral',
      'magistral',
    ],
    icon: 'Mistral.Color',
  },
  {
    keywords: ['llama'],
    patterns: [/(?:^|[^a-z0-9])meta(?:[^a-z0-9]|$)/],
    icon: 'Meta.Color',
  },
  {
    keywords: ['hunyuan', '混元'],
    icon: 'Hunyuan.Color',
  },
  {
    keywords: ['ernie', 'wenxin', 'qianfan', '文心', '千帆'],
    icon: 'Wenxin.Color',
  },
  {
    keywords: ['spark', 'xinghuo', '星火', '讯飞'],
    icon: 'Spark.Color',
  },
  {
    keywords: ['stepfun', 'step-', '阶跃'],
    icon: 'StepFun.Color',
  },
  {
    keywords: ['baichuan', '百川'],
    icon: 'Baichuan.Color',
  },
  {
    keywords: ['internlm', '书生'],
    icon: 'InternLM.Color',
  },
  {
    keywords: ['mimo'],
    icon: 'XiaomiMiMo',
  },
  {
    keywords: ['零一万物'],
    patterns: [/(?:^|[^a-z0-9])yi(?:[^a-z0-9]|$)/],
    icon: 'Yi.Color',
  },
  {
    keywords: ['cohere', 'command'],
    icon: 'Cohere.Color',
  },
  {
    keywords: ['perplexity', 'sonar'],
    icon: 'Perplexity.Color',
  },
  {
    keywords: ['midjourney'],
    patterns: [/(?:^|[^a-z0-9])mj(?:[^a-z0-9]|$)/],
    icon: 'Midjourney',
  },
  {
    keywords: ['flux'],
    icon: 'Flux',
  },
  {
    keywords: ['suno'],
    icon: 'Suno',
  },
  {
    keywords: ['kling', '可灵'],
    icon: 'Kling.Color',
  },
  {
    keywords: ['jimeng', '即梦'],
    icon: 'Jimeng.Color',
  },
  {
    keywords: ['vidu'],
    icon: 'Vidu.Color',
  },
  {
    keywords: ['jina'],
    icon: 'Jina',
  },
  {
    keywords: ['ollama'],
    icon: 'Ollama',
  },
];

function renderMatchedLobeIcon(iconName, size) {
  const normalizedName = lobeIconAliases[iconName] || iconName;
  const [baseKey, subKey] = String(normalizedName).split('.');
  const BaseIcon = LobeIcons[baseKey];
  if (!BaseIcon) {
    return null;
  }

  const IconComponent =
    subKey && BaseIcon[subKey] ? BaseIcon[subKey] : BaseIcon;
  if (
    typeof IconComponent !== 'function' &&
    typeof IconComponent !== 'object'
  ) {
    return null;
  }

  return <IconComponent size={size} />;
}

function matchesModelGroupRule(normalized, rule) {
  if (rule.keywords?.some((keyword) => normalized.includes(keyword))) {
    return true;
  }
  if (rule.patterns?.some((pattern) => pattern.test(normalized))) {
    return true;
  }
  return false;
}

export function getModelGroupIcon(groupName, size = 14) {
  const normalized = String(groupName || '')
    .trim()
    .toLowerCase();
  if (!normalized || normalized === 'all' || normalized === 'auto') {
    return null;
  }

  const matchedRule = MODEL_GROUP_ICON_RULES.find((rule) =>
    matchesModelGroupRule(normalized, rule),
  );

  return matchedRule ? renderMatchedLobeIcon(matchedRule.icon, size) : null;
}
