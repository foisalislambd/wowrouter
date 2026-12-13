# Provider list audit

Source: https://github.com/foisalislambd/all-ai-provider-list (`84cbb02`).
Each row is one entry in `data/providers.json`. Matching uses the slug, the display name, aliases, and the API host. Loopback addresses are not treated as the same provider.

A missing entry is added only when its published base URL is a model API this router can call: OpenAI chat completions, Anthropic Messages, Gemini is not in this gap, OpenAI embeddings, or System One. The base URL, auth header, and models path come from that entry's `api_base_url`, `notes`, and `models.json`, then a no-key `GET /models` and the provider's own site are checked. A public host that does not resolve, or whose site and models URL both fail to show an API, is skipped.

## Totals

- List total: 737
- Already present: 513
- Added: 182
- Skipped: 42

## Already present

| Slug | Name | Matched catalog slug | How |
| --- | --- | --- | --- |
| `302-ai` | 302.AI | `302-ai` | slug |
| `360ai` | 360 AI | `360ai` | slug |
| `9router` | 9router | `9router` | slug |
| `abacus` | Abacus | `abacus` | slug |
| `adapta-web` | Adapta.org (Adapta One Web) | `adapta-web` | slug |
| `adobe-firefly` | Adobe Firefly (Image/Video) | `adobe-firefly` | slug |
| `agentrouter` | AgentRouter | `agentrouter` | slug |
| `agnes` | Agnes AI | `agnes` | slug |
| `agy` | Antigravity CLI | `agy` | slug |
| `ai21` | AI21 Labs | `ai21` | slug |
| `aiand` | ai& | `aiand` | slug |
| `aicodewith` | AI Code With | `aicodewith` | slug |
| `aihorde` | AI Horde | `aihorde` | slug |
| `aihubmix` | AIHubMix | `aihubmix` | slug |
| `aimlapi` | AIMLAPI | `aimlapi` | slug |
| `ainative` | AINative Studio | `ainative` | slug |
| `ainetcafe` | ainetcafe | `ainetcafe` | slug |
| `aionlabs` | AionLabs | `aionlabs` | slug |
| `aiwave` | AIWave | `aiwave` | slug |
| `akashml` | AkashML | `akashml` | slug |
| `aki` | AKI.IO | `aki` | slug |
| `aleph-alpha` | Aleph Alpha | `aleph-alpha` | slug |
| `alibaba-cn` | Alibaba (China) | `alibaba-cn` | slug |
| `alibaba-coding-plan` | Alibaba Coding Plan | `alibaba-coding-plan` | slug |
| `alibaba-coding-plan-cn` | Alibaba Coding Plan (China) | `alibaba-coding-plan-cn` | slug |
| `alibaba-token-plan-cn` | Alibaba Token Plan (China) | `alibaba-token-plan-cn` | slug |
| `amazon-nova` | Amazon Nova | `amazon-nova` | slug |
| `amazon-q` | Amazon Q | `amazon-q` | slug |
| `ambient` | Ambient | `ambient` | slug |
| `amd-token-factory` | AMD Token Factory | `amd-token-factory` | slug |
| `ant-ling` | Ant Ling / Ring (inclusionAI) | `ant-ling` | slug |
| `anthropic` | Anthropic | `anthropic` | slug |
| `antigravity` | Antigravity | `antigravity` | slug |
| `anyapi` | AnyAPI AI | `anyapi` | slug |
| `anyscale` | Anyscale Endpoints | `anyscale` | slug |
| `anysearch-search` | AnySearch | `anysearch-search` | slug |
| `api-airforce` | Api.airforce | `api-airforce` | slug |
| `apisix` | Apache APISIX | `apisix` | slug |
| `arcee` | Arcee AI | `arcee` | slug |
| `assemblyai` | AssemblyAI | `assemblyai` | slug |
| `atlascloud` | AtlasCloud | `atlascloud` | slug |
| `atomic-chat` | Atomic Chat | `atomic-chat` | slug |
| `auggie` | Augment (Auggie CLI) | `auggie` | slug |
| `auriko` | Auriko | `auriko` | slug |
| `aws-polly` | AWS Polly | `aws-polly` | slug |
| `axiom` | Axiom | `axiom` | slug |
| `azure-cognitive-services` | Azure Cognitive Services | `azure-cognitive-services` | slug |
| `azure-openai` | Azure OpenAI | `azure-openai` | slug |
| `bai` | b.ai | `bai` | slug |
| `baichuan` | Baichuan | `baichuan` | slug |
| `baidu-qianfan` | Baidu Qianfan | `baidu-qianfan` | slug |
| `bailian-coding-plan` | Alibaba Token Plan | `bailian-coding-plan` | slug |
| `baseten` | Baseten | `baseten` | slug |
| `bazaarlink` | BazaarLink | `bazaarlink` | slug |
| `bedrock` | Amazon Bedrock | `bedrock` | slug |
| `bee` | Bee by HEOSSI | `bee-heossi` | name |
| `berget` | Berget.AI | `berget` | slug |
| `bifrost` | Bifrost | `bifrost` | slug |
| `black-forest-labs` | Black Forest Labs | `black-forest-labs` | slug |
| `blackbox` | Blackbox AI | `blackbox` | slug |
| `blackbox-web` | Blackbox Web (Subscription) | `blackbox-web` | slug |
| `bluesminds` | BluesMinds | `bluesminds` | slug |
| `braintrust` | Braintrust AI Gateway | `braintrust` | slug |
| `brave-search` | Brave Search | `brave-search` | slug |
| `bria` | Bria AI | `bria` | slug |
| `byteplus` | BytePlus ModelArk | `byteplus` | slug |
| `bytez` | Bytez | `bytez` | slug |
| `cartesia` | Cartesia | `cartesia` | slug |
| `cerebras` | Cerebras | `cerebras` | slug |
| `charm-hyper` | Charm Hyper | `charm-hyper` | slug |
| `chat-oripe` | Chat Oripe | `chat-oripe` | slug |
| `chatanywhere` | ChatAnywhere | `chatanywhere` | slug |
| `chatgpt-web` | ChatGPT Web (Clean Room) | `chatgpt-web` | slug |
| `chatgpt-web-codex` | ChatGPT Web (Codex) | `chatgpt-web-codex` | slug |
| `cheaperinference` | Cheaper Inference | `cheaperinference` | slug |
| `cheapllm` | cheapllm.shop | `cheapllm-shop` | name |
| `chenzk` | Chenzk API | `chenzk` | slug |
| `chipotle` | Chipotle Pepper AI (Free) | `chipotle` | slug |
| `chutes` | Chutes | `chutes` | slug |
| `clarifai` | Clarifai | `clarifai` | slug |
| `claude-code` | Claude Code | `claude-code` | slug |
| `claude-web` | Claude Web | `claude-web` | slug |
| `cline` | Cline | `cline` | slug |
| `clinepass` | ClinePass | `clinepass` | slug |
| `cliproxyapi` | CLIProxyAPI | `cliproxyapi` | slug |
| `closeai` | CloseAI | `closeai-proxy` | host |
| `cloudcode-one` | CloudCode.ONE | `cloudcode-one` | slug |
| `cloudferro` | CloudFerro Sherlock | `cloudferro` | slug |
| `cloudflare-ai-gateway` | Cloudflare AI Gateway | `cloudflare-ai-gateway` | slug |
| `cloudflare-playground` | Cloudflare AI Playground | `cloudflare-playground` | slug |
| `cloudflare-workers-ai` | Cloudflare Workers AI | `cloudflare-workers-ai` | slug |
| `cloudgpu` | CloudGPU | `cloudgpu` | slug |
| `cloudrift` | CloudRift | `cloudrift` | slug |
| `clova-studio` | Naver CLOVA Studio | `clova-studio` | slug |
| `codebuddy-cn` | CodeBuddy CN | `codebuddy-cn` | slug |
| `codestral` | Codestral | `codestral` | slug |
| `codex` | OpenAI Codex | `codex` | slug |
| `codex-app-server` | OpenAI Codex (App-Server) | `codex-app-server` | slug |
| `codex-cloud` | Codex Cloud | `codex-cloud` | slug |
| `cohere` | Cohere | `cohere` | slug |
| `cometapi` | CometAPI | `cometapi` | slug |
| `comfyui` | ComfyUI | `comfyui` | slug |
| `command-code` | Command Code | `command-code` | slug |
| `conol-web` | Conol (Unofficial/Experimental) | `conol-web` | slug |
| `context7` | Context7 (library docs) | `context7` | slug |
| `copilot-m365-web` | Microsoft 365 Copilot (BizChat) | `copilot-m365-web` | slug |
| `copilot-web` | Microsoft Copilot Web | `copilot-web` | slug |
| `coralbricks` | CoralBricks | `coralbricks` | slug |
| `cortecs` | Cortecs | `cortecs` | slug |
| `coze` | Coze (ByteDance) | `coze` | slug |
| `crof` | CrofAI | `crof` | slug |
| `crossmodel` | CrossModel | `crossmodel` | slug |
| `crusoe` | Crusoe | `crusoe` | slug |
| `cursor` | Cursor IDE | `cursor` | slug |
| `cursor-api` | Cursor API | `cursor-api` | slug |
| `dahl` | Dahl | `dahl` | slug |
| `daoxe` | DaoXE | `daoxe` | slug |
| `dasha-compute` | Dasha Compute | `dasha-compute` | slug |
| `dashscope` | Alibaba DashScope | `dashscope` | slug |
| `databricks` | Databricks | `databricks` | slug |
| `datarobot` | DataRobot | `datarobot` | slug |
| `deepai` | DeepAI | `deepai` | slug |
| `deepgram` | Deepgram | `deepgram` | slug |
| `deepinfra` | DeepInfra | `deepinfra` | slug |
| `deepseek` | DeepSeek | `deepseek` | slug |
| `deepseek-web` | DeepSeek Web | `deepseek-web` | slug |
| `devin` | Devin | `devin` | slug |
| `devin-cli` | Devin CLI | `devin-cli` | slug |
| `devin-cli-agentic` | Devin CLI Agentic Bridge | `devin-cli-agentic` | slug |
| `devin-desktop` | Devin Desktop | `devin-desktop` | slug |
| `dgrid` | DGrid | `dgrid` | slug |
| `dify` | Dify | `dify` | slug |
| `digitalocean` | DigitalOcean | `digitalocean` | slug |
| `dinference` | DInference | `dinference` | slug |
| `discountedtokens` | DiscountedTokens | `discountedtokens` | slug |
| `dit` | DIT.ai | `dit` | slug |
| `dmxapi` | DMXAPI | `dmxapi` | slug |
| `docker-model-runner` | Docker Model Runner | `docker-model-runner` | slug |
| `dothoosh` | DotHoosh | `dothoosh` | slug |
| `doubao` | Doubao | `doubao` | slug |
| `doubao-web` | Dola Web (ByteDance) | `doubao-web` | slug |
| `drun` | D.Run | `drun` | slug |
| `duckduckgo-web` | DuckDuckGo AI Chat | `duckduckgo-web` | slug |
| `dxnt` | DXNT / DX Token | `dxnt` | slug |
| `ebcloud` | EBCloud | `ebcloud` | slug |
| `eden-ai` | Eden AI | `eden-ai` | slug |
| `electronhub` | Electron Hub | `electronhub` | slug |
| `elevenlabs` | ElevenLabs | `elevenlabs` | slug |
| `empiriolabs` | EmpirioLabs AI | `empiriolabs` | slug |
| `empower` | Empower | `empower` | slug |
| `envoy-agent-router` | Envoy Agent Router | `envoy-agent-router` | slug |
| `eurouter` | EURouter | `eurouter` | slug |
| `evroc` | evroc | `evroc` | slug |
| `exa-search` | Exa Search | `exa-search` | slug |
| `factory` | Factory | `factory` | slug |
| `fal-ai` | Fal.ai | `fal-ai` | slug |
| `fastrouter` | FastRouter | `fastrouter` | slug |
| `featherless-ai` | Featherless AI | `featherless-ai` | slug |
| `fenayai` | FenayAI | `fenayai` | slug |
| `firecrawl` | Firecrawl | `firecrawl` | slug |
| `fireworks` | Fireworks AI | `fireworks` | slug |
| `fishaudio` | Fish Audio | `fishaudio` | slug |
| `free-ai` | Free.ai | `free-ai` | slug |
| `freeaiapikey` | FreeAIAPIKey | `freeaiapikey` | slug |
| `freebuff` | Freebuff | `freebuff` | slug |
| `freeinference` | FreeInference | `freeinference` | slug |
| `freemodel-dev` | FreeModel.dev | `freemodel-dev` | slug |
| `freetheai` | FreeTheAi | `freetheai` | slug |
| `friendli` | Friendli | `friendli` | slug |
| `frogbot` | FrogBot | `frogbot` | slug |
| `g4f-gemini` | g4f.space — Gemini | `g4f-gemini` | slug |
| `g4f-groq` | g4f.space — Groq | `g4f-groq` | slug |
| `g4f-nvidia` | g4f.space — NVIDIA | `g4f-nvidia` | slug |
| `g4f-ollama` | g4f.space — Ollama | `g4f-ollama` | slug |
| `g4f-pollinations` | g4f.space — Pollinations | `g4f-pollinations` | slug |
| `galadriel` | Galadriel | `galadriel` | slug |
| `gcore` | Gcore Everywhere Inference | `gcore` | slug |
| `gemini-business` | Gemini Business (Enterprise) | `gemini-business` | slug |
| `gemini-web` | Gemini Web (Free) | `gemini-web` | slug |
| `getgoapi` | GoAPI | `getgoapi` | slug |
| `ghe-copilot` | GitHub Enterprise Copilot | `ghe-copilot` | slug |
| `gigachat` | GigaChat (Sber) | `gigachat` | slug |
| `gisoo` | Gisoo | `gisoo` | slug |
| `github-copilot` | GitHub Copilot | `github-copilot` | slug |
| `github-models` | GitHub Models | `github-models` | slug |
| `gitlab-duo` | GitLab Duo | `gitlab-duo` | slug |
| `gitlawb` | Gitlawb Opengateway (MiMo) | `gitlawb` | slug |
| `gitlawb-gmi` | Gitlawb Opengateway (GMI Cloud) | `gitlawb-gmi` | slug |
| `gladia` | Gladia | `gladia` | slug |
| `glhf` | Glhf.chat | `glhf` | slug |
| `glm-cn` | GLM Coding (China) | `glm-cn` | slug |
| `glm-coding` | GLM Coding | `glm-coding` | slug |
| `gmicloud` | GMICloud | `gmicloud` | slug |
| `google-ai-studio` | Google AI Studio | `google-ai-studio` | slug |
| `google-pse-search` | Google Programmable Search | `google-pse-search` | slug |
| `gpt4all` | GPT4All | `gpt4all` | slug |
| `greenpt` | GreenPT | `greenpt` | slug |
| `grok-cli` | Grok Build | `grok-cli` | slug |
| `grok-web` | Grok Web (Subscription) | `grok-web` | slug |
| `groq` | Groq | `groq` | slug |
| `haiper` | Haiper | `haiper` | slug |
| `hcnsec` | Huancheng Public API | `hcnsec` | slug |
| `helicone` | Helicone | `helicone` | slug |
| `helixmind` | HelixMind | `helixmind` | slug |
| `helyxai` | Helyx AI | `helyxai` | slug |
| `heroku` | Heroku AI | `heroku` | slug |
| `hetzner` | Hetzner | `hetzner` | slug |
| `hostinger-router` | Hostinger Router | `hostinger` | host |
| `hpc-ai` | HPC-AI | `hpc-ai` | slug |
| `huggingchat` | HuggingChat (Free) | `huggingchat` | slug |
| `huggingface` | HuggingFace Inference | `huggingface` | slug |
| `hume` | Hume AI | `hume` | slug |
| `hyperagent` | HyperAgent (Unofficial/Experimental) | `hyperagent` | slug |
| `hyperbolic` | Hyperbolic | `hyperbolic` | slug |
| `ideogram` | Ideogram | `ideogram` | slug |
| `iflow` | iFlow | `iflow` | slug |
| `iflytek` | iFlytek Spark | `iflytek` | slug |
| `impossibl` | Impossibl | `impossibl` | slug |
| `inception` | Inception | `inception` | slug |
| `inceptron` | Inceptron | `inceptron` | slug |
| `inco` | Inco | `inco` | slug |
| `infercom` | Infercom | `infercom` | slug |
| `inference-net` | Inference.net | `inference-net` | slug |
| `inferenceapis` | Inference APIs | `inferenceapis` | slug |
| `infermatic` | Infermatic | `infermatic` | slug |
| `inferx` | InferX | `inferx` | slug |
| `infini-ai` | Infini-AI GenStudio | `infini-ai` | slug |
| `infinity-emb` | Infinity | `infinity` | name |
| `inflection` | Inflection | `inflection` | slug |
| `infomaniak` | Infomaniak AI Services | `infomaniak` | slug |
| `inner-ai` | Inner.ai (Subscription) | `inner-ai` | slug |
| `internlm` | InternLM (Intern-S1) | `internlm` | slug |
| `inworld` | Inworld | `inworld` | slug |
| `io-net` | io.net | `io-net` | slug |
| `ionos` | IONOS AI Model Hub | `ionos` | slug |
| `iteracompute` | IteraCompute | `iteracompute` | slug |
| `jalapeno` | Jalapeno Cloud | `jalapeno` | slug |
| `jan` | Jan.ai | `jan` | slug |
| `jev-api-pro` | Jev API Pro | `jev-api-pro` | slug |
| `jiekou` | Jiekou.AI | `jiekou` | slug |
| `jina-ai` | Jina AI (Foundation API) | `jina-ai` | slug |
| `jina-reader` | Jina Reader (r.jina.ai) | `jina-reader` | slug |
| `jules` | Google Jules | `jules` | slug |
| `kenari` | Kenari | `kenari` | slug |
| `kie` | KIE.AI | `kie` | slug |
| `kilo-gateway` | Kilo Gateway | `kilo-gateway` | slug |
| `kilocode` | Kilo Code | `kilocode` | slug |
| `kimi-ai-coding` | Kimi For Coding | `kimi-ai-coding` | slug |
| `kimi-coding` | Kimi Code CLI | `kimi-coding` | slug |
| `kimi-coding-apikey` | Kimi Code API Key | `kimi-coding-apikey` | slug |
| `kimi-web` | Kimi Web | `kimi-web` | slug |
| `kiro` | Kiro AI | `kiro` | slug |
| `kluster` | Kluster.ai | `kluster` | slug |
| `koboldcpp` | KoboldCpp | `koboldcpp` | slug |
| `kong-ai-gateway` | Kong AI Gateway | `kong-ai-gateway` | slug |
| `krutrim` | Krutrim | `krutrim` | slug |
| `lambda-ai` | Lambda AI | `lambda-ai` | slug |
| `laozhang` | LaoZhang AI | `laozhang` | slug |
| `lemonade` | Lemonade Server | `lemonade` | slug |
| `lemondata` | LemonData | `lemondata` | slug |
| `leonardo` | Leonardo AI | `leonardo` | slug |
| `lepton` | Lepton AI | `lepton` | slug |
| `lilac` | Lilac | `lilac` | slug |
| `linkup-search` | Linkup Search | `linkup-search` | slug |
| `liquid` | Liquid AI | `liquid` | slug |
| `litellm` | LiteLLM | `litellm` | slug |
| `literouter` | LiteRouter | `literouter` | slug |
| `llama-cpp` | llama.cpp | `llama-cpp` | slug |
| `llamafile` | Llamafile | `llamafile` | slug |
| `llamagate` | LlamaGate | `llamagate` | slug |
| `llm-gateway` | LLM Gateway | `llm-gateway` | slug |
| `llm-kiwi` | LLM.Kiwi | `llm-kiwi` | slug |
| `llm7` | LLM7.io | `llm7` | slug |
| `llmtr` | LLMTR | `llmtr` | slug |
| `lm-studio` | LM Studio | `lm-studio` | slug |
| `lmarena` | Arena (Free) | `lmarena` | slug |
| `lmdeploy` | LMDeploy | `lmdeploy` | slug |
| `localai` | LocalAI | `localai` | slug |
| `logfare` | Logfare | `logfare` | slug |
| `longcat` | LongCat AI | `longcat` | slug |
| `luma` | Luma AI | `luma` | slug |
| `lyceum` | Lyceum | `lyceum` | slug |
| `magnific` | Magnific | `magnific` | slug |
| `mancer` | Mancer | `mancer` | slug |
| `maritalk` | Maritalk | `maritalk` | slug |
| `martian` | Martian Gateway | `martian` | slug |
| `martllm` | MartLLM | `martllm` | slug |
| `maxai` | MaxAI | `maxai` | slug |
| `meganova-ai` | MegaNova AI | `meganova-ai` | slug |
| `merge-gateway` | Merge Gateway | `merge-gateway` | slug |
| `meta-ai` | Meta AI | `meta-ai` | slug |
| `meta-llama` | Meta Llama API | `meta-llama` | slug |
| `minimax` | MiniMax | `minimax` | slug |
| `minimax-cn` | Minimax (China) | `minimax-cn` | slug |
| `minimax-cn-token-plan` | MiniMax Token Plan (China) | `minimax-cn-token-plan` | slug |
| `minimax-token-plan` | MiniMax Token Plan | `minimax-token-plan` | slug |
| `mistral` | Mistral AI | `mistral` | slug |
| `mixedbread` | Mixedbread AI | `mixedbread` | slug |
| `mixlayer` | Mixlayer | `mixlayer` | slug |
| `mlx-gemma` | MLX Gemma 26B | `mlx-gemma` | slug |
| `mlx-lm` | MLX-LM | `mlx-lm` | slug |
| `mlx-qwen` | MLX Qwen 3.8 27B | `mlx-qwen` | slug |
| `mnn-ai` | MNN AI | `mnn-ai` | slug |
| `modal` | Modal | `modal` | slug |
| `modelscope` | ModelScope | `modelscope` | slug |
| `monsterapi` | MonsterAPI | `monsterapi` | slug |
| `moonshot` | Moonshot AI | `moonshot` | slug |
| `moonshot-cn` | Moonshot AI (China) | `moonshot-cn` | slug |
| `morph` | Morph | `morph` | slug |
| `muse-code` | Muse Code (Meta) | `muse-code` | slug |
| `muse-spark-web` | Muse Spark Web (Meta AI) | `muse-spark-web` | slug |
| `naga-ac` | Naga.ac | `naga-ac` | slug |
| `nan` | NaN | `nan` | slug |
| `nanogpt` | NanoGPT | `nanogpt` | slug |
| `nara` | NaraRouter | `nara` | slug |
| `navy` | NavyAI | `navy` | slug |
| `near-ai` | NEAR AI Cloud | `near-ai` | slug |
| `nebius` | Nebius AI Studio | `nebius` | slug |
| `neon` | Neon AI Gateway | `neon` | slug |
| `nextbit` | NextBit | `nextbit` | slug |
| `nimble-search` | Nimble Search | `nimble-search` | slug |
| `nlpcloud` | NLP Cloud | `nlpcloud` | slug |
| `nomic` | Nomic | `nomic` | slug |
| `notion-web` | Notion AI Web (Unofficial/Experimental) | `notion-web` | slug |
| `nous-research` | Nous Research | `nous-research` | slug |
| `novita` | Novita | `novita` | slug |
| `nscale` | nScale | `nscale` | slug |
| `nube` | Nube.sh | `nube` | slug |
| `nvidia-nim` | NVIDIA NIM | `nvidia-nim` | slug |
| `oci` | OCI Generative AI | `oci` | slug |
| `ofoxai` | OfoxAI | `ofoxai` | slug |
| `ollama` | Ollama | `ollama` | slug |
| `ollama-cloud` | Ollama Cloud | `ollama-cloud` | slug |
| `ollama-search` | Ollama Search | `ollama-search` | slug |
| `omniroute` | OmniRoute | `omniroute` | slug |
| `oneminai` | 1min.AI | `oneminai` | slug |
| `oobabooga` | oobabooga | `oobabooga` | slug |
| `openadapter` | OpenAdapter | `openadapter` | slug |
| `openai` | OpenAI | `openai` | slug |
| `opencode` | OpenCode Free | `opencode` | slug |
| `opencode-go` | OpenCode Go | `opencode-go` | slug |
| `opencode-zen` | OpenCode Zen | `opencode-zen` | slug |
| `openference` | Openference | `openference` | slug |
| `openference-api` | Openference API | `openference-api` | slug |
| `openinference` | OpenInference | `openinference` | slug |
| `openrouter` | OpenRouter | `openrouter` | slug |
| `openvecta` | OpenVecta | `openvecta` | slug |
| `openvino` | OpenVINO Model Server | `openvino` | slug |
| `opper` | Opper | `opper` | slug |
| `orcarouter` | OrcaRouter | `orcarouter` | slug |
| `orq` | Orq.ai AI Gateway | `orq` | slug |
| `ovhcloud` | OVHcloud AI | `ovhcloud` | slug |
| `paraloncloud` | ParalonCloud | `paraloncloud` | slug |
| `parasail` | Parasail | `parasail` | slug |
| `pendra` | Pendra | `pendra` | slug |
| `perceptron` | Perceptron | `perceptron` | slug |
| `perplexity` | Perplexity | `perplexity` | slug |
| `perplexity-agent` | Perplexity Agent | `perplexity-agent` | slug |
| `perplexity-search` | Perplexity Search | `perplexity-search` | slug |
| `perplexity-web` | Perplexity Web (Pro/Max) | `perplexity-web` | slug |
| `phala` | Phala | `phala` | slug |
| `piapi` | PiAPI | `piapi` | slug |
| `pinecone` | Pinecone Inference | `pinecone` | slug |
| `pioneer` | Pioneer AI | `pioneer` | slug |
| `plamo` | PLaMo | `plamo` | slug |
| `playht` | PlayHT | `playht` | slug |
| `plugsky` | Plugsky | `plugsky` | slug |
| `poe` | Poe | `poe` | slug |
| `poe-web` | Poe Web (Subscription) | `poe-web` | slug |
| `poixe-ai` | Poixe AI | `poixe-ai` | slug |
| `pollinations` | Pollinations AI | `pollinations` | slug |
| `poolside` | Poolside | `poolside` | slug |
| `portkey` | Portkey | `portkey` | slug |
| `predibase` | Predibase | `predibase` | slug |
| `prism-api` | Prism API | `prism-api` | slug |
| `privatemode` | Privatemode AI | `privatemode` | slug |
| `promptql` | PromptQL (Unofficial/Experimental) | `promptql` | slug |
| `publicai` | PublicAI | `publicai` | slug |
| `puter` | Puter.js | `puter` | slug |
| `qiniu` | Qiniu | `qiniu` | slug |
| `qoder` | Qoder | `qoder` | slug |
| `qwen-cloud` | Qwen Cloud | `qwen-cloud` | slug |
| `qwen-cloud-token-plan` | Qwen Cloud Token Plan | `qwen-cloud-token-plan` | slug |
| `recraft` | Recraft | `recraft` | slug |
| `reflection` | Reflection | `reflection-ai` | host |
| `refuseless` | Refuseless | `refuseless` | slug |
| `regolo` | Regolo AI | `regolo` | slug |
| `reka` | Reka AI | `reka` | slug |
| `relace` | Relace | `relace` | slug |
| `replicate` | Replicate | `replicate` | slug |
| `requesty` | Requesty | `requesty` | slug |
| `resemble` | Resemble AI | `resemble` | slug |
| `respan` | Respan (Keywords AI) | `respan` | slug |
| `rev-ai` | Rev AI | `rev-ai` | slug |
| `rime` | Rime | `rime` | slug |
| `routeway` | Routeway | `routeway` | slug |
| `routing-run` | routing.run | `routing-run` | slug |
| `runcrate` | Runcrate | `runcrate` | slug |
| `runinfra` | RunInfra | `runinfra` | slug |
| `runpod` | RunPod Serverless | `runpod` | slug |
| `runware` | Runware | `runware` | slug |
| `runwayml` | Runway | `runwayml` | slug |
| `sagg` | SAGG | `sagg` | slug |
| `sakana-fugu` | Sakana AI (Fugu) | `sakana-fugu` | slug |
| `salad` | Salad AI Gateway | `salad` | slug |
| `sambanova` | SambaNova | `sambanova` | slug |
| `sap-ai-core` | SAP AI Core | `sap-ai-core` | slug |
| `sarvam` | Sarvam AI | `sarvam` | slug |
| `scaleway` | Scaleway | `scaleway` | slug |
| `scnet` | SCNet Token Plan | `scnet` | slug |
| `scx` | SCX.ai | `scx` | slug |
| `sdwebui` | SD WebUI | `sdwebui` | slug |
| `sealion` | SEA-LION | `sealion` | slug |
| `searchapi-search` | SearchAPI | `searchapi-search` | slug |
| `searxng-search` | SearXNG Search | `searxng-search` | slug |
| `seekai` | SeekAi | `seekai` | slug |
| `segmind` | Segmind | `segmind` | slug |
| `sensenova` | SenseNova | `sensenova` | slug |
| `serper-search` | Serper Search | `serper-search` | slug |
| `sglang` | SGLang | `sglang` | slug |
| `siliconflow` | SiliconFlow | `siliconflow` | slug |
| `snowflake-cortex` | Snowflake Cortex | `snowflake-cortex` | slug |
| `sonar-engine` | Sonar Engine | `sonar-engine` | slug |
| `soniox` | Soniox | `soniox` | slug |
| `speechmatics` | Speechmatics | `speechmatics` | slug |
| `speka` | Speka AI | `speka` | slug |
| `stability-ai` | Stability AI | `stability-ai` | slug |
| `stackit` | STACKIT AI Model Serving | `stackit` | slug |
| `standardcompute` | Standard Compute | `standardcompute` | slug |
| `stepfun` | StepFun | `stepfun` | slug |
| `stepfun-step-plan` | StepFun Step Plan (China) | `stepfun-step-plan` | slug |
| `stepfun-step-plan-global` | StepFun Step Plan (Global) | `stepfun-step-plan-global` | slug |
| `sumopod` | SumoPod | `sumopod` | slug |
| `suno` | Suno | `suno` | slug |
| `switchpoint` | Switchpoint | `switchpoint` | slug |
| `synthetic` | Synthetic | `synthetic` | slug |
| `t3-web` | t3.chat (Pro/Free) | `t3-web` | slug |
| `tabbyapi` | TabbyAPI | `tabbyapi` | slug |
| `tabitoken` | TabiToken | `tabitoken` | slug |
| `tavily-search` | Tavily Search | `tavily-search` | slug |
| `tencent` | Tencent Hunyuan | `tencent` | slug |
| `tencent-aistudio-web` | Tencent AI Studio (Free) | `tencent-aistudio-web` | slug |
| `tencent-token-plan` | Tencent Token Plan | `tencent-token-plan` | slug |
| `tencent-tokenhub` | Tencent TokenHub | `tencent-tokenhub` | slug |
| `tensorx` | TensorX | `tensorx` | slug |
| `the-grid-ai` | The Grid AI | `the-grid` | host |
| `thebai` | TheB.AI | `thebai` | slug |
| `therouter` | TheRouter | `therouter` | slug |
| `thinking-machines` | Thinking Machines | `thinking-machines` | slug |
| `tinfoil` | Tinfoil | `tinfoil` | slug |
| `tinycms-web` | TinyCMS Web (Free/Sub) | `tinycms-web` | slug |
| `tinyfish` | TinyFish Fetch | `tinyfish` | slug |
| `together` | Together AI | `together` | slug |
| `token-kiosk` | Token Kiosk | `token-kiosk` | slug |
| `tokenreply` | TokenReply | `tokenreply` | slug |
| `tokenrouter` | TokenRouter | `tokenrouter` | slug |
| `topaz` | Topaz | `topaz` | slug |
| `trae` | Trae | `trae` | slug |
| `triton` | NVIDIA Triton | `triton` | slug |
| `truefoundry` | TrueFoundry AI Gateway | `truefoundry` | slug |
| `typhoon` | Typhoon | `typhoon` | slug |
| `uc` | UC (uncensored.com) | `uc` | slug |
| `uc-direct` | UC Direct (uncensored.com) | `uc-direct` | slug |
| `udio` | Udio | `udio` | slug |
| `uncloseai` | UncloseAI | `uncloseai` | slug |
| `unify` | Unify.ai | `unify` | slug |
| `unorouter` | UnoRouter | `unorouter` | slug |
| `upstage` | Upstage | `upstage` | slug |
| `v0-vercel` | v0 (Vercel) | `v0-vercel` | slug |
| `v0-vercel-web` | v0 Vercel Web (Code Gen) | `v0-vercel-web` | slug |
| `venice` | Venice | `venice` | slug |
| `venice-web` | Venice Web (Privacy) | `venice-web` | slug |
| `veoaifree-web` | Veo AI Free | `veoaifree-web` | slug |
| `vercel-ai-gateway` | Vercel AI Gateway | `vercel-ai-gateway` | slug |
| `vertex-ai` | Google Vertex AI | `vertex-ai` | slug |
| `vertex-partner` | Vertex AI Partners | `vertex-partner` | slug |
| `vllm` | vLLM | `vllm` | slug |
| `void-ai` | Void AI | `void-ai` | slug |
| `volcengine-agent-plan` | Volcengine Ark Agent Plan | `volcengine-agent-plan` | slug |
| `volcengine-coding-plan` | Volcengine Ark Coding Plan | `volcengine-coding-plan` | slug |
| `voyage` | Voyage AI | `voyage` | slug |
| `vultr` | Vultr Inference | `vultr` | slug |
| `wafer` | Wafer | `wafer` | slug |
| `wallaby` | Wallaby | `wallaby` | slug |
| `wally` | Wally | `runanywhere` | host |
| `wandb` | Weights & Biases | `wandb` | slug |
| `watsonx` | IBM watsonx.ai Gateway | `watsonx` | slug |
| `wayscloud` | WAYSCloud | `wayscloud` | slug |
| `writer` | Writer | `writer` | slug |
| `x-search` | X Search (Grok) | `x-search` | slug |
| `x5lab` | X5Lab | `x5lab` | slug |
| `xai` | xAI | `xai` | slug |
| `xai-oauth` | xAI OAuth (Grok) | `xai-oauth` | slug |
| `xiaomi` | Xiaomi | `xiaomi` | slug |
| `xiaomi-mimo-token-plan` | Xiaomi MiMo Token Plan | `xiaomi-mimo-token-plan` | slug |
| `xinference` | XInference | `xinference` | slug |
| `xiurouter` | XiuRouter | `xiurouter` | slug |
| `xquik-search` | Xquik X Search | `xquik-search` | slug |
| `yandex` | Yandex Cloud AI Studio | `yandex` | slug |
| `yi` | Yi (01.AI) | `yi` | slug |
| `yolo-auto` | Yolo-Auto | `yolo-auto` | slug |
| `youcom-search` | You.com Search | `youcom-search` | slug |
| `yuanbao-web` | Tencent Yuanbao (Free) | `yuanbao-web` | slug |
| `zai-web` | Z.ai Web | `zai-web` | slug |
| `zcode` | ZCode (GLM Coding Plan) | `zcode` | slug |
| `zed` | Zed IDE | `zed` | slug |
| `zed-hosted` | Zed Hosted Models | `zed-hosted` | slug |
| `zenmux` | ZenMux | `zenmux` | slug |
| `zenmux-free` | ZenMux Free (Web) | `zenmux-free` | slug |
| `zerolimitai` | ZeroLimitAI | `zerolimitai` | slug |
| `zhipu` | Z.ai (Zhipu AI) | `zhipu` | slug |
| `zro` | Zro | `zro` | slug |
| `zylo-api` | Zylo API | `zylo-api` | slug |

## Added

| Slug | Name | Protocol | Base URL | Check |
| --- | --- | --- | --- | --- |
| `11book` | 11book | OpenAIChat | `https://api.11book.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `aapi` | AAPI | OpenAIChat | `https://aapi.ai/v1` | GET models 401, api-shaped, docs name the host |
| `abliteratedllm` | AbliteratedLLM | OpenAIChat | `https://api.abliteratedllm.dev/v1` | GET models 200, api-shaped, docs name the host |
| `abliteration-ai` | abliteration.ai | OpenAIChat | `https://api.abliteration.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `above` | above.dev | OpenAIChat | `https://api.above.dev/v1` | GET models 200, api-shaped, docs http 200 |
| `adaption` | Adaption | OpenAIChat | `https://api.prod.adaptionlabs.ai/api/v1` | GET models 401, api-shaped, docs http 200 |
| `adzuki` | Adzuki AI | OpenAIChat | `https://adzukiai.com/v1` | GET models 401, api-shaped, docs name the host |
| `ai-router` | AI-ROUTER | OpenAIChat | `https://api.ai-router.dev/v1` | GET models 401, api-shaped, docs http 200 |
| `aigrow` | AIGROW | OpenAIChat | `https://aigrow.gg/v1` | GET models 200, api-shaped, docs name the host |
| `aipg` | AI Power Grid | OpenAIChat | `https://api.aipowergrid.io/v1` | GET models 200, api-shaped, docs http 200 |
| `airub` | airub | OpenAIChat | `https://api.airub.ru/v1` | GET models 401, api-shaped, docs http 200 |
| `aistupidlevel` | AI Stupid Level | OpenAIChat | `https://aistupidlevel.info/v1` | GET models 401, api-shaped, docs name the host |
| `aixy` | Aixy | OpenAIChat | `https://api.aixy-gateway.com/v1` | GET models 401, api-shaped, docs http 200 |
| `anonrouter` | AnonRouter | OpenAIChat | `https://api.anonrouter.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `antdigital` | Ant Digital MaaS | OpenAIChat | `https://maas-api.antdigital.com/v1` | GET models 401, api-shaped, docs http 200 |
| `anythingllm` | AnythingLLM | OpenAIChat | `http://localhost:3001/api/v1/openai` | local server, not probed |
| `api2d` | API2D | OpenAIChat | `https://oa.api2d.net/v1` | GET models 200, api-shaped, docs http 403 |
| `apiko` | APIKO | OpenAIChat | `https://api.apiko.app/v1` | GET models 401, api-shaped, docs http 200 |
| `arliai` | ArliAI | OpenAIChat | `https://api.arliai.com/v1` | GET models 401, api-shaped, docs http 200 |
| `asi1` | ASI:One | OpenAIChat | `https://api.asi1.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `atlara` | Atlara | OpenAIChat | `https://api.atlara.ai/v1` | GET models 401, api-shaped, docs http 404 |
| `augure` | Augure | OpenAIChat | `https://api.augureai.ca/v1` | GET models 401, api-shaped, docs name the host |
| `avian` | Avian | OpenAIChat | `https://api.avian.io/v1` | GET models 200, api-shaped, docs http 200 |
| `bettertoken` | BetterToken | OpenAIChat | `https://bettertoken.ai/v1` | GET models 401, api-shaped, docs name the host |
| `blueclaw` | Blue Claw | OpenAIChat | `https://openai.blueclaw.network/v1` | GET models 401, api-shaped, docs name the host |
| `bothub` | Bothub | OpenAIChat | `https://openai.bothub.ru/v1` | GET models 401, api-shaped, docs http 200 |
| `boundless` | Boundless | OpenAIChat | `https://api.inference.boundless.network/v1` | GET models 401, api-shaped, docs http 200 |
| `brocoding` | Brocoding | OpenAIChat | `https://brocod.ing/v1` | GET models 401, api-shaped, docs name the host |
| `bumo` | Bumo Router | OpenAIChat | `https://router.bumo.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `cheapaimodel` | cheapaimodel | OpenAIChat | `https://api.cheapaimodel.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `cheapest-token` | CheapestToken | OpenAIChat | `https://api.cheapest-token.com/v1` | GET models 401, api-shaped, docs http 200 |
| `computorail` | Computorail | OpenAIChat | `https://api.computorail.net/v1` | GET models 401, api-shaped, docs http 200 |
| `concentrate` | Concentrate | OpenAIChat | `https://api.concentrate.ai/v1` | GET models 200, api-shaped, docs http 403 |
| `confidential-ai` | Confidential AI | OpenAIChat | `https://api.confidential.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `core42` | Core42 Compass | OpenAIChat | `https://api.core42.ai/v1` | GET models 400, api-shaped, docs http 200 |
| `cscxigua` | 水果 AI 中转站 | OpenAIChat | `https://api.cscxigua.com/v1` | GET models 401, api-shaped, docs name the host |
| `dekallm` | Deka LLM (Cloudeka) | OpenAIChat | `https://dekallm.cloudeka.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `diffbot` | Diffbot LLM | OpenAIChat | `https://llm.diffbot.com/rag/v1` | GET models 200, api-shaped, docs http 200 |
| `doubleword` | Doubleword | OpenAIChat | `https://api.doubleword.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `echo` | Echo | OpenAIChat | `https://echo.tracerml.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `engy` | engy | OpenAIChat | `https://api.engy.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `entrim` | Entrim | OpenAIChat | `https://api.entrim.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `exo` | exo | OpenAIChat | `http://localhost:52415/v1` | local server, not probed |
| `ezkielyna` | Ezkielyna | OpenAIChat | `https://api.ezkielyna.store/v1` | GET models 401, api-shaped, docs name the host |
| `fastchat` | FastChat | OpenAIChat | `http://localhost:8000/v1` | local server, not probed |
| `fiftyx` | 50X | OpenAIChat | `https://api.ai.50x.energy/v1` | GET models 401, api-shaped, docs http 200 |
| `fortytwo` | Fortytwo | OpenAIChat | `https://api.fortytwo.network/v1` | GET models 401, api-shaped, docs http 200 |
| `foundry-local` | Foundry Local | OpenAIChat | `http://localhost:5273/v1` | local server, not probed |
| `fpt-ai` | FPT AI Marketplace | OpenAIChat | `https://mkp-api.fptcloud.com/v1` | GET models 200, api-shaped, docs http 200 |
| `glama` | Glama Gateway | OpenAIChat | `https://glama.ai/api/gateway/openai/v1` | GET models 200, api-shaped, docs name the host |
| `gpustack` | GPUStack | OpenAIChat | `http://localhost/v1` | local server, not probed |
| `graphn` | GraphN | OpenAIChat | `https://model.graphn.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `hopper` | Hopper | OpenAIChat | `https://api.withhopper.com/v1` | GET models 401, api-shaped, docs http 200 |
| `huawei-maas` | Huawei Cloud MAAS | OpenAIChat | `https://api.modelarts-maas.com/openai/v1` | GET models 400, api-shaped, docs http 200 |
| `hubris` | Hubris | OpenAIChat | `https://api.hubris.pw/v1` | GET models 200, api-shaped, docs http 200 |
| `humain` | HUMAIN | OpenAIChat | `https://api.node.humainaic.com/v1` | GET models 401, api-shaped, docs http 403 |
| `imagera` | Imagera LLM API | OpenAIChat | `https://api.imagera.ai/llm/v1` | GET models 200, api-shaped, docs http 200 |
| `imagerouter` | ImageRouter | OpenAIChat | `https://api.imagerouter.io/v1/openai` | POST chat 401, api-shaped, docs http 200 |
| `impact-relay` | Impact Relay | OpenAIChat | `https://api.impact-relay.com/v1` | GET models 200, api-shaped, docs http 200 |
| `infer` | Infer by Flow7 | OpenAIChat | `https://infer.flow7.org/v1` | GET models 401, api-shaped, docs name the host |
| `inferall` | InferAll | OpenAIChat | `https://api.inferall.ai/v1` | GET models 200, api-shaped, docs name the host |
| `inference-coop` | Inference Cooperative | OpenAIChat | `https://gateway.inference.coop/v1` | GET models 401, api-shaped, docs http 200 |
| `inferris` | Inferris | OpenAIChat | `https://api.inferris.ai/v1` | GET models 401, api-shaped, docs name the host |
| `infersia` | Infersia | OpenAIChat | `https://api.infersia.com/v1` | GET models 200, api-shaped, docs http 200 |
| `isoquant` | Isoquant | OpenAIChat | `https://api.isoquant.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `jev-agent` | Jev Agent | SystemOne | `https://jev-agent.com/api/v1` | GET models 200, api-shaped, docs name the host |
| `joingonka` | JoinGonka | OpenAIChat | `https://gate.joingonka.ai/v1` | GET models 200, api-shaped, docs name the host |
| `jzstoken` | JZSTOKEN | OpenAIChat | `https://jzstoken.com/api/v1` | GET models 401, api-shaped, docs name the host |
| `kantro` | Kantro | OpenAIChat | `https://kantro.dev/v1` | GET models 401, api-shaped, docs http 200 |
| `keln` | Keln | OpenAIChat | `https://api.keln.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `kitani` | Kitani | OpenAIChat | `https://api.kitani.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `klavo` | Klavo AI | OpenAIChat | `https://api.klavo.ru/v1` | GET models 200, api-shaped, docs name the host |
| `klokintegration` | klokintegration.se | OpenAIChat | `https://api-gw.klok.ipaas.se/proxy/kloker-key/v1` | GET models 401, api-shaped, docs http 200 |
| `korouter` | KoRouter | OpenAIChat | `https://korouter.ai/v1` | GET models 401, api-shaped, docs name the host |
| `kosmik` | Kosmik Compute | OpenAIChat | `https://api.koscompute.com/v1` | GET models 200, api-shaped, docs name the host |
| `kt-token-factory` | KT Token Factory | OpenAIChat | `https://api.tokenfactory.kt.com/v1` | GET models 401, api-shaped, docs http 200 |
| `kuae-cloud-coding-plan` | KUAE Cloud Coding Plan | OpenAIChat | `https://coding-plan-endpoint.kuaecloud.net/v1` | POST chat 401, api-shaped, docs http 200 |
| `kunavo` | Kunavo | OpenAIChat | `https://api.kunavo.com/v1` | GET models 401, api-shaped, docs http 200 |
| `langdock` | Langdock | OpenAIChat | `https://api.langdock.com/openai/eu/v1` | GET models 401, api-shaped, docs http 200 |
| `lanyun` | Lanyun MaaS | OpenAIChat | `https://maas-api.lanyun.net/v1` | GET models 200, api-shaped, docs http 200 |
| `lemonfox` | Lemonfox.ai | OpenAIChat | `https://api.lemonfox.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `linkagi` | LinkAGI | OpenAIChat | `https://api.linktoagi.com/v1` | GET models 401, api-shaped, docs name the host |
| `lithosai` | LithosAI | OpenAIChat | `https://api.lithosai.cloud/v1` | GET models 401, api-shaped, docs http 200 |
| `llama-stack` | Llama Stack | OpenAIChat | `http://localhost:8321/v1` | local server, not probed |
| `llamaedge` | LlamaEdge | OpenAIChat | `http://localhost:8080/v1` | local server, not probed |
| `logits` | Logits | OpenAIChat | `https://api.logits.com/v1` | GET models 200, api-shaped, docs name the host |
| `lowrouter` | LowRouter | OpenAIChat | `https://api.lowrouter.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `lucidquery` | LucidQuery | OpenAIChat | `https://api.lucidquery.com/v1` | GET models 200, api-shaped, docs http 200 |
| `mallard` | Mallard AI | OpenAIChat | `https://api.mallardai.co.uk/v1` | GET models 200, api-shaped, docs name the host |
| `mammouth` | Mammouth AI | OpenAIChat | `https://api.mammouth.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `melious` | Melious | OpenAIChat | `https://api.melious.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `meragpt` | meraGPT | OpenAIChat | `https://meragpt.com/v1` | GET models 200, api-shaped, docs name the host |
| `mistral-rs` | mistral.rs | OpenAIChat | `http://localhost:1234/v1` | local server, not probed |
| `mlc-llm` | MLC LLM | OpenAIChat | `http://127.0.0.1:8000/v1` | local server, not probed |
| `moark` | Moark | OpenAIChat | `https://moark.com/v1` | GET models 200, api-shaped, docs name the host |
| `modelis` | Modelis | OpenAIChat | `https://modelishub.com/v1` | GET models 401, api-shaped, docs name the host |
| `modelrush` | ModelRush | OpenAIChat | `https://api.modelrush.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `modelry` | Modelry | OpenAIChat | `https://api.tokenaimodels.com/v1` | GET models 200, api-shaped, docs name the host |
| `modular` | Modular | OpenAIChat | `https://api.modular.com/v1` | GET models 401, api-shaped, docs http 200 |
| `moneo` | Moneo | OpenAIChat | `https://api.moneo.one/v1` | GET models 200, api-shaped, docs name the host |
| `morpheus` | Morpheus | OpenAIChat | `https://api.mor.org/api/v1` | GET models 200, api-shaped, docs http 200 |
| `morse` | Morse | OpenAIChat | `https://inference.trymorse.ai/v1` | GET models 200, api-shaped, docs name the host |
| `munito` | Munito AI | OpenAIChat | `https://api.munito.ai/inference/v1` | GET models 200, api-shaped, docs http 404 |
| `neuralwatt` | Neuralwatt | OpenAIChat | `https://api.neuralwatt.com/v1` | GET models 200, api-shaped, docs http 200 |
| `nexa-sdk` | Nexa SDK | OpenAIChat | `http://127.0.0.1:18181/v1` | local server, not probed |
| `nodecode` | Nodecode | OpenAIChat | `https://api.nodecode.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `nokeep` | nokeep | OpenAIChat | `https://nokeep.ai/v1` | GET models 200, api-shaped, docs name the host |
| `normahub` | Norma (NormaHub) | OpenAIChat | `https://api.normahub.cc/v1` | GET models 200, api-shaped, docs http 404 |
| `notholy` | NotHoly | OpenAIChat | `https://api.notholy.com/v1` | GET models 200, api-shaped, docs http 200 |
| `oathbreaker` | Oathbreaker AI | OpenAIChat | `https://oathbreaker.ai/v1` | GET models 200, api-shaped, docs name the host |
| `obscurify` | Obscurify.ai | OpenAIChat | `https://obscurify.ai/v1` | GET models 200, api-shaped, docs name the host |
| `ohmygpt` | OhMyGPT | OpenAIChat | `https://api.ohmygpt.com/v1` | GET models 200, api-shaped, docs http 200 |
| `opencheap` | OpenCheap | OpenAIChat | `https://api.opencheap.si/v1` | GET models 401, api-shaped, docs http 200 |
| `openllm` | OpenLLM | OpenAIChat | `http://localhost:3000/v1` | local server, not probed |
| `openreason` | OpenReason | OpenAIChat | `https://api.openreason.app/v1` | GET models 401, api-shaped, docs http 200 |
| `openuncensored` | OpenUncensored | OpenAIChat | `https://api.openuncensored.com/v1` | GET models 200, api-shaped, docs name the host |
| `outerlabs` | Outer Labs | OpenAIChat | `https://api.outerlabs.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `parallel` | Parallel | OpenAIChat | `https://api.parallel.ai` | GET models 401, api-shaped, docs http 200 |
| `pareto` | Pareto Inference | OpenAIChat | `https://api.paretoinference.com/v1` | GET models 200, api-shaped, docs http 200 |
| `phase` | Phase Router | OpenAIChat | `https://router.phase.xyz/v1` | GET models 200, api-shaped, docs name the host |
| `powerspring` | Powerspring | OpenAIChat | `https://api.powerspring.eu/v1` | GET models 200, api-shaped, docs http 200 |
| `ppio` | PPIO | OpenAIChat | `https://api.ppinfra.com/v3/openai` | GET models 200, api-shaped, docs http 200 |
| `primalabs` | PrimaLabs | OpenAIChat | `https://api.primalabs.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `prime-intellect` | Prime Intellect Inference | OpenAIChat | `https://api.pinference.ai/api/v1` | GET models 200, api-shaped, docs http 200 |
| `proxystacks` | ProxyStacks Relay | OpenAIChat | `https://proxystacks.com/v1` | GET models 401, api-shaped, docs name the host |
| `qcode` | QCode.cc | OpenAIChat | `https://api.qcode.cc/openai/v1` | GET models 401, api-shaped, docs http 200 |
| `qihang-ai` | QiHang | OpenAIChat | `https://api.qhaigc.net/v1` | GET models 401, api-shaped, docs http 200 |
| `qora-api` | Qora API | OpenAIChat | `https://qoraapi.com/v1` | GET models 401, api-shaped, docs http 200 |
| `ramalama` | RamaLama | OpenAIChat | `http://localhost:8080/v1` | local server, not probed |
| `rayline` | Rayline | Anthropic | `https://api.rayline.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `ruapi` | RuAPI | OpenAIChat | `https://www.ruapi.ai/v1` | GET models 401, api-shaped, docs name the host |
| `rubk` | Rubk | OpenAIChat | `https://rubk.ai/v1` | GET models 200, api-shaped, docs name the host |
| `sandbase` | SandBase | OpenAIChat | `https://api.sandbase.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `seb-ai` | Seb AI | OpenAIChat | `https://sebaioffical.lovable.app/api/sebaiapi` | GET models 200, api-shaped, docs http 200 |
| `smartoken` | SmarToken | OpenAIChat | `https://thesmartoken.com/v1` | GET models 200, api-shaped, docs name the host |
| `sokkan` | SOKKAN Router | OpenAIChat | `https://router.sokkan.ch/v1` | GET models 200, api-shaped, docs name the host |
| `sophnet` | SophNet | OpenAIChat | `https://www.sophnet.com/api/open-apis/v1` | GET models 200, api-shaped, docs name the host |
| `sparrowcodes` | SparrowCodes | OpenAIChat | `https://api.sparrowcodes.com/v1` | GET models 200, api-shaped, docs name the host |
| `steadyrouter` | SteadyRouter | OpenAIChat | `https://api.steadyrouter.com/v1` | GET models 401, api-shaped, docs http 200 |
| `stepping-stone` | stepping stone AG | OpenAIChat | `https://llm.stoney-cloud.com/v1` | GET models 401, api-shaped, docs http 200 |
| `streamlake` | StreamLake (Kuaishou Vanchin) | OpenAIChat | `https://vanchin.streamlake.ai/api/gateway/v1/endpoints` | GET models 401, api-shaped, docs http 400 |
| `suanliqiao` | Suanliqiao | OpenAIChat | `https://suanliqiao.cn/v1` | GET models 401, api-shaped, docs name the host |
| `subconscious` | Subconscious | Anthropic | `https://api.subconscious.dev/v1` | GET models 401, api-shaped, docs http 200 |
| `submodel` | submodel | OpenAIChat | `https://llm.submodel.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `synthorai` | Synthorai | OpenAIChat | `https://synthorai.io/v1` | GET models 401, api-shaped, docs name the host |
| `t-systems` | T-Systems AI Foundation Services | OpenAIChat | `https://llm-server.llmhub.t-systems.net/v2` | GET models 403, api-shaped, docs http 200 |
| `teamorouter` | TeamoRouter | OpenAIChat | `https://api.teamorouter.com/v1` | GET models 401, api-shaped, docs http 200 |
| `teapot-router` | Teapot Router | OpenAIChat | `https://api.teapotrouter.com/v1` | GET models 401, api-shaped, docs http 200 |
| `tei` | Text Embeddings Inference (TEI) | Embedding | `http://localhost:8080/v1` | local server, not probed |
| `tencent-coding-plan` | Tencent Coding Plan (China) | OpenAIChat | `https://api.lkeap.cloud.tencent.com/coding/v3` | Distinct from the Token Plan on the same host. Chat is /coding/v3/chat/completions. |
| `tencent-token-plan-intl` | Tencent Token Plan (International) | OpenAIChat | `https://tokenhub-intl.tencentcloudmaas.com/plan/v3` | GET models 401, api-shaped, docs http 200 |
| `tenstorrent` | Tenstorrent | OpenAIChat | `https://console.tenstorrent.com/v1` | GET models 401, api-shaped, docs http 200 |
| `tgi` | Text Generation Inference (TGI) | OpenAIChat | `http://localhost:8080/v1` | local server, not probed |
| `thruapi` | ThruAPI | OpenAIChat | `https://thruapi.com/v1` | GET models 401, api-shaped, docs name the host |
| `toapis` | ToAPIs | OpenAIChat | `https://toapis.com/v1` | GET models 401, api-shaped, docs name the host |
| `tokengo` | TokenGo | OpenAIChat | `https://api.tokengo.com/v1` | GET models 401, api-shaped, docs http 200 |
| `tokenify` | Tokenify | OpenAIChat | `https://api.tokenify.dev/v1` | GET models 200, api-shaped, docs http 200 |
| `tokenlab` | TokenLab | OpenAIChat | `https://api.tokenlab.sh/v1` | GET models 200, api-shaped, docs http 200 |
| `tokenwatt` | TokenWatt | OpenAIChat | `https://api.tokenwatt.io/v1` | GET models 200, api-shaped, docs http 200 |
| `trtllm-serve` | TensorRT-LLM (trtllm-serve) | OpenAIChat | `http://localhost:8000/v1` | local server, not probed |
| `trustedrouter` | TrustedRouter | OpenAIChat | `https://api.trustedrouter.com/v1` | GET models 200, api-shaped, docs http 200 |
| `trustedtokens` | TrustedTokens | OpenAIChat | `https://api.trustedtokens.eu/v1` | GET models 401, api-shaped, docs http 200 |
| `twinkle-model` | Twinkle Model | OpenAIChat | `https://big-model.smart-agi.com/v1` | GET models 401, api-shaped, docs name the host |
| `umans-ai` | Umans AI | OpenAIChat | `https://api.code.umans.ai/v1` | GET models 200, api-shaped, docs http 200 |
| `unbiased` | Pareto by Unbiased | OpenAIChat | `https://api.unbiased.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `uncensuredai` | UncensuredAI | OpenAIChat | `https://uncensuredai.com/v1` | GET models 401, api-shaped, docs name the host |
| `unchain-ai` | Unchain | OpenAIChat | `https://unchain-ai.com/v1` | GET models 401, api-shaped, docs name the host |
| `unrestricted` | Unrestricted | OpenAIChat | `https://api.unrestricted.sh/v1` | GET models 200, api-shaped, docs http 200 |
| `uplinkswitch` | UplinkSwitch | OpenAIChat | `https://api.uplinkswitch.com/v1` | GET models 200, api-shaped, docs http 200 |
| `vancine` | Vancine | OpenAIChat | `https://vancine.com/v1` | GET models 401, api-shaped, docs name the host |
| `verda` | Verda | OpenAIChat | `https://inference.verda.com/v1` | GET models 401, api-shaped, docs http 200 |
| `vispark` | Vispark | OpenAIChat | `https://api.lab.vispark.in/v1` | GET models 200, api-shaped, docs http 200 |
| `vivgrid` | Vivgrid | OpenAIChat | `https://api.vivgrid.com/v1` | GET models 401, api-shaped, docs http 200 |
| `wamo` | WAMO 万模汇 | OpenAIChat | `https://aiwmh.com/v1` | GET models 401, api-shaped, docs name the host |
| `watt` | Watt Cloud | OpenAIChat | `https://api.watt-cloud.com/v1` | GET models 403, api-shaped, docs name the host |
| `webwright` | WebWright | OpenAIChat | `https://webwright.ai/v1` | GET models 200, api-shaped, docs name the host |
| `xhuoapi` | XHuoAPI | OpenAIChat | `https://api.xhuoapi.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `xpersona` | Xpersona | OpenAIChat | `https://www.xpersona.co/v1` | GET models 200, api-shaped, docs name the host |
| `xxapi` | xxapi | OpenAIChat | `https://xxapi.ai/v1` | GET models 401, api-shaped, docs name the host |
| `zeldoc` | Zeldoc | OpenAIChat | `https://api.zeldoc.ai/v1` | GET models 401, api-shaped, docs http 200 |
| `zenifra` | Zenifra | OpenAIChat | `https://ai.zenifra.com/v1` | GET models 200, api-shaped, docs http 200 |
| `zerogpu` | ZeroGPU | OpenAIChat | `https://api.zerogpu.ai/v1` | GET models 200, api-shaped, docs http 200 |

## Skipped

| Slug | Name | Reason |
| --- | --- | --- |
| `autarcho` | Autarcho | Could not confirm a model API. The models host did not resolve or the TLS check failed. |
| `cedarllm` | CedarLLM | Could not confirm a model API. GET /models was not an API response (410) and the provider site did not name that host. |
| `cirrascale` | Cirrascale AI Inference Suite | Chat is published at /apis/v2/chat, not /chat/completions, so the OpenAI chat executor would miss it. |
| `contextual-ai` | Contextual AI | Component API (rerank, parse, or model-select). It does not serve chat on a wire protocol this router speaks. |
| `d-id` | D-ID | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `decart` | Decart | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `getimg` | getimg.ai | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `gikyapi` | Giky API | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `hedra` | Hedra | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `heygen` | HeyGen | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `kagi` | Kagi API | Search API is not one of the wired search providers. |
| `kling` | Kling AI | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `krea` | Krea | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `lmnt` | LMNT | Speech API is not the OpenAI /audio/speech route this router calls. |
| `ltx` | LTX API | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `meshy` | Meshy | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `model-oracle-ai` | Model Oracle AI | Could not confirm a model API. GET /models was not an API response (403) and the provider site did not name that host. |
| `modelslab` | ModelsLab | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `moondream` | Moondream Cloud | Component API (rerank, parse, or model-select). It does not serve chat on a wire protocol this router speaks. |
| `murf` | Murf AI | Speech API is not the OpenAI /audio/speech route this router calls. |
| `neuphonic` | Neuphonic | Speech API is not the OpenAI /audio/speech route this router calls. |
| `notdiamond` | Not Diamond | Does not serve model completions on OpenAI chat, Anthropic messages, or Gemini generateContent. |
| `pixverse` | PixVerse | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `prodia` | Prodia | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `serpapi` | SerpApi | Search API is not one of the wired search providers. |
| `shopaipro` | Shop AI Pro | The published API is a Codex Responses gateway. WowRouter sends chat completions for every provider except Codex. |
| `smallest-ai` | Smallest.ai Waves | Speech API is not the OpenAI /audio/speech route this router calls. |
| `speechify` | Speechify API | Speech API is not the OpenAI /audio/speech route this router calls. |
| `spitch` | Spitch | Speech API is not the OpenAI /audio/speech route this router calls. |
| `superbot-gg` | superbot | Could not confirm a model API. GET /models was not an API response (200) and the provider site did not name that host. |
| `sync-so` | sync. | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `synthesia` | Synthesia | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `tavus` | Tavus | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `tripo` | Tripo AI | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `twelvelabs` | TwelveLabs | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `typecast` | Typecast | Speech API is not the OpenAI /audio/speech route this router calls. |
| `ultravox` | Ultravox | Speech API is not the OpenAI /audio/speech route this router calls. |
| `valyu` | Valyu | Search API is not one of the wired search providers. |
| `vidu` | Vidu | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `wavespeed` | WaveSpeedAI | Native image or video API. It is not OpenAI-compatible, and no existing media executor speaks this vendor's path and headers. |
| `wellsaid` | WellSaid Labs | Speech API is not the OpenAI /audio/speech route this router calls. |
| `zeroentropy` | ZeroEntropy | Rerank or retrieval API is not the OpenAI /embeddings route. |
## Existing rows updated

- `infinity` was an empty local stub with the same name as the Infinity embeddings server. Its base URL is now `http://localhost:7997/v1`, and embedding calls go to `/embeddings`. The list entry `infinity-emb` is that same server, so it was not added again.
- `wayscloud` and `gcore` send the saved key as `x-api-key`. Gcore has no default host. The provider page asks for the deployment host from the Gcore console, and Test connection explains when that host is missing.
- `tencent-coding-plan` is its own provider at `https://api.lkeap.cloud.tencent.com/coding/v3`. The Token Plan stays on `/plan/v3`.
