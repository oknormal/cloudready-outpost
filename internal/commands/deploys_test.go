package commands

import "testing"

func TestDeploys(t *testing.T) {
	for want, all := range map[string][]string{
		"deploy other": {
			// packages with a version or a longer name
			"npx wrangler@latest deploy", "npx --yes wrangler@4 deploy", "npx aws-cdk deploy", "npx aws-cdk@2 deploy --all", "npx cdk@latest deploy", "npx -y vercel@latest --prod",
			"npx netlify-cli deploy --prod", "npx firebase-tools deploy", "npx serverless@3 deploy", "npx sst@latest deploy --stage production", "npx @changesets/cli publish",
			"npx -p aws-cdk cdk deploy", "npx --package aws-cdk cdk deploy", "bunx wrangler@latest deploy", "pnpm dlx wrangler@4 deploy", "npx eas-cli submit", "npx @railway/cli up",
			// programs that run others, and scripts
			"pnpm wrangler deploy", "pnpm cdk deploy", "yarn cdk deploy", "yarn wrangler pages deploy dist", "bun x wrangler deploy", "bun run deploy", "bun run deploy:prod",
			"bun run scripts/deploy.ts", "bun deploy.ts", "deno task deploy", "deno run -A scripts/deploy.ts", "deno publish", "npm --prefix infra run deploy", "npm -w web run deploy",
			"npm run -w web deploy", "npm run deploy -w web", "npm --workspace web publish", "npm pub", "npm exec -w web cdk deploy", "pnpm --filter web deploy", "pnpm --filter web run deploy",
			"pnpm -F web run deploy", "pnpm -C infra run deploy", "pnpm --filter infra exec cdk deploy", "pnpm --filter @a/b publish", "pnpm -r publish", "yarn --cwd infra deploy",
			"yarn workspace web deploy", "yarn workspaces foreach -A run deploy", "yarn workspaces run deploy", "yarn npm publish", "npx lerna publish", "npx lerna run deploy --scope web",
			"npx turbo run deploy", "turbo run build deploy --filter=web", "turbo deploy", "npx nx run web:deploy", "npx nx run web:deploy:production", "nx deploy web", "nx run-many -t build,deploy",
			"nx affected --target=deploy", "npm run deploy --dry-run", "npm run deploy -- --dry-run", "pnpm run deploy --help", "bash scripts/deploy.sh --dry-run", "./deploy.sh --help",
			"npx supabase functions deploy", "npx supabase db push", "npx prisma migrate deploy", "npx convex deploy", "npx semantic-release", "npx gh-pages -d dist", "npm publish --dry-run=false",
			"npm publish --dry-run false", "npm publish # --dry-run",
			// the cloud
			"aws --profile prod s3 sync dist s3://shop", "aws --region us-east-1 s3 cp a s3://shop", "aws s3 cp ./f s3://b/f", "aws s3 sync s3://a s3://b", "aws s3 mv s3://a/f .",
			`aws s3 sync dist "$BUCKET"`, "aws s3 rm s3://b/f", "aws route53 change-resource-record-sets --x", "aws --profile prod ecs update-service --service web --force-new-deployment",
			`aws --profile prod --region us-east-1 cloudfront create-invalidation --distribution-id X --paths "/*"`, "aws rds reboot-db-instance --db-instance-identifier x",
			"aws --profile prod --region us-east-1 --output json lambda update-function-code --function-name x --zip-file fileb://x.zip", "aws deploy push --application-name x",
			"gcloud run deploy web --source .", "gcloud --project x --account y --region z run deploy web", "gcloud app deploy", "gcloud builds submit --tag gcr.io/x/y",
			"gcloud storage cp a gs://shop", "gsutil -m rsync -r dist gs://shop", `gsutil -h "Cache-Control:no-cache" cp a gs://shop`, "az webapp deploy -n x",
			"kubectl --context prod -n shop apply -f x.yml", "kubectl --context prod --namespace shop --kubeconfig x --cluster c apply -f y", "kubectl apply --dry-run=none -f x",
			"kubectl rollout restart deploy/web", "kubectl create deployment x --image=y", "helm -n shop upgrade web .", "helm upgrade x y", "helm push web.tgz oci://x", "helmfile sync", "cdktf deploy",
			"cdk --profile prod --region x -c a=b -c c=d deploy", "terraform -chdir=infra apply", "terragrunt run-all apply", "fly scale count 2", "vercel", "vercel --prod", "vercel deploy --prebuilt",
			"vercel promote x", "ansible-playbook site.yml", "ansible-playbook -i hosts site.yml",
			// files with such a name
			"node --env-file .env scripts/deploy.mjs", "node --import tsx scripts/deploy.ts", "node -r dotenv/config scripts/deploy.js", "npx tsx scripts/deploy.ts", "npx tsx watch scripts/deploy.ts",
			"bash -euo pipefail scripts/deploy.sh", "bash -x scripts/deploy.sh", "python3 -u scripts/deploy.py", "ruby -w deploy.rb", "php -d a=b deploy.php", "php -f deploy.php", "source ./deploy.sh",
			"node node_modules/.bin/cdk deploy", "node node_modules/wrangler/bin/wrangler.js deploy", "python -m twine upload dist/*", "python3 -m build && python3 -m twine upload dist/*",
			"python3 -m awscli s3 rm s3://b/f",
			// behind something else
			"uv run twine upload dist/*", "uv run --with twine twine upload dist/*", "uv run -m twine upload dist/*", "uv run scripts/deploy.py", "uv publish", "poetry run python scripts/deploy.py",
			"poetry publish --build", "pdm publish", "bundle exec cap production deploy", "aws-vault exec prod -- npx cdk deploy", "aws-vault exec prod npx cdk deploy",
			"op run --env-file=.env -- npx cdk deploy", "doppler run -- npm run deploy", "dotenv -e .env.prod -- npx cdk deploy", "dotenvx run -f .env -- npm publish", "mise exec -- npx cdk deploy",
			`mise x -c "npm publish"`, "mise exec node@20 -- npm publish", "direnv exec . npm run deploy -- --dry-run", "nix develop -c npm publish", "nix shell nixpkgs#nodejs -c npm publish",
			"conda run -n x twine upload dist/*", "corepack pnpm publish", "cross-env A=b npm run deploy",
			// images and packages
			"docker stack deploy -c x.yml shop", "docker --context prod push o/r", "docker image push o/r", "docker compose -f a.yml push", "docker compose build --push", "dotnet nuget push x.nupkg",
			"nuget push x.nupkg", "gem push x.gem", "cargo publish", "goreleaser release --clean", "docker images -q | xargs -I {} docker push {}",
			"make -C infra deploy", "make deploy ARGS=--dry-run", "make -j4 build deploy", "just deploy prod", "just build deploy", "task docs:publish", "mvn -pl api clean deploy", "./gradlew :app:publish",
			"./gradlew publishToMavenCentral",
		},
		"deploy read other": {
			"npm publish && echo --dry-run",
		},
		"other": {
			// only the name of a folder, a package, a container or a target in between
			"pnpm --filter @shop/deploy build", "yarn --cwd packages/deploy build", "make -C infra/deploy lint", "make -C deploy test", "mvn -pl services/deploy test", "./gradlew :deploy:build",
			"docker build -t push .", "docker logs push", "docker exec push ls", "docker run x git push", "docker compose run web git push", "docker rm push", "turbo run build --filter deploy",
			"nx test deploy", "nx run deploy:build", "gcloud run services describe deploy", "npm run build -w packages/deploy", "node scripts/build.mjs deploy",
			// it only says what it would do, or how it is used
			"npm publish --dry-run", "npm --dry-run publish", "cargo publish --dry-run", "cargo publish -n", "wrangler deploy --dry-run", "npx wrangler@4 deploy --dry-run --outdir dist",
			"kubectl apply --dry-run=client -f x.yaml", "kubectl create deployment x --image=y --dry-run=client -o yaml", "helm upgrade --dry-run x y", "goreleaser release --snapshot --clean",
			"cdk deploy --help", "docker compose push --help", "npx vercel --help", "bash -n deploy.sh", "node --check deploy.js", "ruby -c deploy.rb", "php -l deploy.php", "make -n deploy",
			"make deploy-docs-check", "just deploy-check", "npm run deploy:dry-run", "turbo run deploy --dry", "aws s3 sync dist s3://shop --dryrun", "ansible-playbook --check site.yml",
			// it only reads, or brings something here
			"kubectl rollout status deploy/web", "kubectl auth can-i create pods", "kubectl config set-context x", "aws s3 cp s3://b/f .", "aws s3 sync s3://b/f ./data", "aws s3 cp s3://b/f - --profile prod",
			"aws lambda get-function --function-name send-email", "aws cloudformation describe-stacks --stack-name deploy-prod", "aws logs start-query", "aws configure set region x",
			"aws eks update-kubeconfig --name x", "fly scale show", "vercel projects ls", "vercel login", "vercel build --prod", "vercel env pull", "helm repo update", "terragrunt run-all plan",
			"gcloud storage cp gs://shop/a .", "gsutil cp gs://shop/a .", "supabase db diff", "prisma migrate dev", "npm run test:deploy", "deno test deploy.test.ts", "bun test deploy",
			"uv run pytest -k publish", "python -m pytest -k deploy", "python3 -m http.server", "mise install", "nix build .#deploy", "doppler secrets", "poetry add publish", "dotnet publish -c Release",
			`node -e "console.log('deploy')" deploy`, `python3 -c "print(1)" deploy`, `perl -pi -e 's/a/b/' deploy.md`, `ruby -ne 'print' deploy.rb`, "node --test deploy.test.js",
		},
	} {
		for _, command := range all {
			if got := Look(command).String(); got != want {
				t.Errorf("%s\n is %q and not %q", command, got, want)
			}
		}
	}
}
